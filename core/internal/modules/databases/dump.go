package databases

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"jarvis.local/core/internal/fail"
)

// DumpFormat identifies the portable JSON dump envelope.
const DumpFormat = "jarvis-db-dump-v1"

// MaxDumpBytes bounds an assembled dump; MaxRowsPerBatch bounds the values
// handled at once so an import never materialises an unbounded batch.
const (
	MaxDumpBytes    = 100 << 20
	MaxRowsPerBatch = 10000
)

// Logical column types shared by every engine.
const (
	logicalInt       = "int"
	logicalBigint    = "bigint"
	logicalReal      = "real"
	logicalText      = "text"
	logicalBlob      = "blob"
	logicalBool      = "bool"
	logicalTimestamp = "timestamp"
)

// Dump is the jarvis-db-dump-v1 envelope: logical schema and data only, no
// users, privileges or passwords.
type Dump struct {
	Format string      `json:"format"`
	Source DumpSource  `json:"source"`
	Tables []DumpTable `json:"tables"`
}

// DumpSource records where the dump came from.
type DumpSource struct {
	Engine     Engine `json:"engine"`
	Database   string `json:"database"`
	ExportedAt string `json:"exportedAt"`
}

// DumpTable is one table with its logical columns and rows. Blob values are
// []byte and encoding/json serialises them as base64 strings.
type DumpTable struct {
	Name    string       `json:"name"`
	Columns []DumpColumn `json:"columns"`
	Rows    [][]any      `json:"rows"`
}

// DumpColumn is one logical column definition.
type DumpColumn struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Nullable   bool   `json:"nullable"`
	PrimaryKey bool   `json:"primaryKey"`
}

var (
	errDumpFormat            = fail.New(http.StatusBadRequest, "invalid_dump_format", "Format de dump non pris en charge.")
	errDumpTooLarge          = fail.New(http.StatusRequestEntityTooLarge, "dump_too_large", "Le dump dépasse la limite de 100 Mo.")
	errDumpBatchTooLarge     = fail.New(http.StatusRequestEntityTooLarge, "dump_batch_too_large", "Un lot du dump dépasse la limite de 10 000 valeurs.")
	errInvalidImportMode     = fail.New(http.StatusBadRequest, "invalid_import_mode", "Mode d'import invalide.")
	errInvalidDumpTable      = fail.New(http.StatusBadRequest, "invalid_dump_table", "Table du dump invalide.")
	errInvalidDumpColumn     = fail.New(http.StatusBadRequest, "invalid_dump_column", "Colonne du dump invalide.")
	errInvalidDumpValue      = fail.New(http.StatusBadRequest, "invalid_dump_value", "Valeur du dump invalide.")
	errUnsupportedColumnType = fail.New(http.StatusBadRequest, "unsupported_column_type", "Type de colonne non pris en charge.")
	errDumpExportFailed      = fail.New(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.")
	errDumpImportFailed      = fail.New(http.StatusBadGateway, "import_failed", "Import de la base de données impossible.")
)

// columnDDL renders one column definition for the target engine. It returns an
// empty string for an unknown logical type or an identifier that cannot be
// safely quoted.
func columnDDL(engine Engine, col DumpColumn) string {
	ddlType, ok := logicalTypeDDL(engine, col.Type)
	if !ok {
		return ""
	}
	quoted, err := quoteIdent(engine, col.Name)
	if err != nil {
		return ""
	}
	def := quoted + " " + ddlType
	if !col.Nullable || col.PrimaryKey {
		def += " NOT NULL"
	}
	if col.PrimaryKey {
		def += " PRIMARY KEY"
	}
	return def
}

func logicalTypeDDL(engine Engine, logical string) (string, bool) {
	switch engine {
	case EngineSQLite:
		switch logical {
		case logicalInt:
			return "INTEGER", true
		case logicalBigint:
			return "BIGINT", true
		case logicalReal:
			return "REAL", true
		case logicalText:
			return "TEXT", true
		case logicalBlob:
			return "BLOB", true
		case logicalBool:
			return "BOOLEAN", true
		case logicalTimestamp:
			return "TIMESTAMP", true
		}
	case EngineMySQL:
		switch logical {
		case logicalInt:
			return "INT", true
		case logicalBigint:
			return "BIGINT", true
		case logicalReal:
			return "DOUBLE", true
		case logicalText:
			return "TEXT", true
		case logicalBlob:
			return "BLOB", true
		case logicalBool:
			return "BOOLEAN", true
		case logicalTimestamp:
			return "DATETIME", true
		}
	case EnginePostgres:
		switch logical {
		case logicalInt:
			return "INTEGER", true
		case logicalBigint:
			return "BIGINT", true
		case logicalReal:
			return "DOUBLE PRECISION", true
		case logicalText:
			return "TEXT", true
		case logicalBlob:
			return "BYTEA", true
		case logicalBool:
			return "BOOLEAN", true
		case logicalTimestamp:
			return "TIMESTAMP", true
		}
	}
	return "", false
}

// exportDump reads the logical schema and data of one database. It opens and
// closes the target itself, then refuses a dump above MaxDumpBytes.
func exportDump(ctx context.Context, c Connection, database string) (Dump, error) {
	if err := validateDatabaseName(database); err != nil {
		return Dump{}, err
	}
	if c.Engine == EngineSQLite {
		if err := requireSQLiteDir(c.Path); err != nil {
			return Dump{}, err
		}
		// Opening SQLite creates the file: never let an export create a
		// database that does not exist.
		if _, err := os.Stat(filepath.Join(c.Path, database+".db")); err != nil {
			if os.IsNotExist(err) {
				return Dump{}, errDatabaseNotFound
			}
			return Dump{}, fail.Wrap(http.StatusBadRequest, "invalid_path", "Le dossier SQLite est invalide.", err)
		}
	}
	db, err := openEngineDB(ctx, c, database, false)
	if err != nil {
		return Dump{}, err
	}
	defer db.Close()

	names, err := listDumpTables(ctx, db, c.Engine, database)
	if err != nil {
		return Dump{}, err
	}
	dump := Dump{
		Format: DumpFormat,
		Source: DumpSource{
			Engine:     c.Engine,
			Database:   database,
			ExportedAt: time.Now().UTC().Format(time.RFC3339),
		},
		Tables: []DumpTable{},
	}
	for _, name := range names {
		table, err := exportDumpTable(ctx, db, c.Engine, name)
		if err != nil {
			return Dump{}, err
		}
		dump.Tables = append(dump.Tables, table)
	}

	encoded, err := json.Marshal(dump)
	if err != nil {
		return Dump{}, fail.Wrap(http.StatusInternalServerError, "internal", "Erreur interne.", err)
	}
	if len(encoded) > MaxDumpBytes {
		return Dump{}, errDumpTooLarge
	}
	return dump, nil
}

func listDumpTables(ctx context.Context, db *sql.DB, engine Engine, database string) ([]string, error) {
	var query string
	var args []any
	switch engine {
	case EngineSQLite:
		query = `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`
	case EngineMySQL:
		query = `SELECT table_name FROM information_schema.tables
			WHERE table_schema = ? AND table_type = 'BASE TABLE' ORDER BY table_name`
		args = append(args, database)
	case EnginePostgres:
		query = `SELECT tablename FROM pg_catalog.pg_tables WHERE schemaname = 'public' ORDER BY tablename`
	default:
		return nil, errInvalidEngine
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
	}
	return names, nil
}

func exportDumpTable(ctx context.Context, db *sql.DB, engine Engine, name string) (DumpTable, error) {
	quoted, err := quoteIdent(engine, name)
	if err != nil {
		return DumpTable{}, errInvalidDumpTable
	}
	columns, err := dumpTableColumns(ctx, db, engine, name)
	if err != nil {
		return DumpTable{}, err
	}
	rows, err := dumpTableRows(ctx, db, engine, quoted, columns)
	if err != nil {
		return DumpTable{}, err
	}
	return DumpTable{Name: name, Columns: columns, Rows: rows}, nil
}

func dumpTableColumns(ctx context.Context, db *sql.DB, engine Engine, table string) ([]DumpColumn, error) {
	switch engine {
	case EngineSQLite:
		quoted, err := quoteIdent(engine, table)
		if err != nil {
			return nil, errInvalidDumpTable
		}
		rows, err := db.QueryContext(ctx, "PRAGMA table_info("+quoted+")")
		if err != nil {
			return nil, errDumpExportFailed
		}
		defer rows.Close()
		columns := []DumpColumn{}
		for rows.Next() {
			var cid int
			var name, declaredType string
			var notNull, pk int
			var defaultValue sql.NullString
			if err := rows.Scan(&cid, &name, &declaredType, &notNull, &defaultValue, &pk); err != nil {
				return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
			}
			columns = append(columns, DumpColumn{
				Name:       name,
				Type:       sqliteLogicalType(declaredType),
				Nullable:   notNull == 0 && pk == 0,
				PrimaryKey: pk > 0,
			})
		}
		if err := rows.Err(); err != nil {
			return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
		}
		return columns, nil
	case EngineMySQL:
		rows, err := db.QueryContext(ctx,
			`SELECT column_name, data_type, column_type, is_nullable, column_key
			 FROM information_schema.columns
			 WHERE table_schema = DATABASE() AND table_name = ?
			 ORDER BY ordinal_position`, table)
		if err != nil {
			return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
		}
		defer rows.Close()
		columns := []DumpColumn{}
		for rows.Next() {
			var name, dataType, columnType, nullable, key string
			if err := rows.Scan(&name, &dataType, &columnType, &nullable, &key); err != nil {
				return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
			}
			columns = append(columns, DumpColumn{
				Name:       name,
				Type:       mysqlLogicalType(dataType, columnType),
				Nullable:   strings.EqualFold(nullable, "YES"),
				PrimaryKey: strings.EqualFold(key, "PRI"),
			})
		}
		if err := rows.Err(); err != nil {
			return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
		}
		return columns, nil
	case EnginePostgres:
		rows, err := db.QueryContext(ctx,
			`SELECT c.column_name, c.data_type, c.is_nullable,
			        EXISTS (
			            SELECT 1
			            FROM information_schema.table_constraints tc
			            JOIN information_schema.key_column_usage kcu
			              ON tc.constraint_name = kcu.constraint_name
			             AND tc.table_schema = kcu.table_schema
			             AND tc.table_name = kcu.table_name
			            WHERE tc.constraint_type = 'PRIMARY KEY'
			              AND tc.table_schema = c.table_schema
			              AND tc.table_name = c.table_name
			              AND kcu.column_name = c.column_name
			        ) AS is_pk
			 FROM information_schema.columns c
			 WHERE c.table_schema = 'public' AND c.table_name = $1
			 ORDER BY c.ordinal_position`, table)
		if err != nil {
			return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
		}
		defer rows.Close()
		columns := []DumpColumn{}
		for rows.Next() {
			var name, dataType, nullable string
			var isPK bool
			if err := rows.Scan(&name, &dataType, &nullable, &isPK); err != nil {
				return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
			}
			columns = append(columns, DumpColumn{
				Name:       name,
				Type:       postgresLogicalType(dataType),
				Nullable:   strings.EqualFold(nullable, "YES"),
				PrimaryKey: isPK,
			})
		}
		if err := rows.Err(); err != nil {
			return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
		}
		return columns, nil
	default:
		return nil, errInvalidEngine
	}
}

// dumpTableRows reads rows in MaxRowsPerBatch pages. Primary-key ordering (or
// rowid/ordinals when there is none) keeps pages stable across offsets.
func dumpTableRows(ctx context.Context, db *sql.DB, engine Engine, quoted string, columns []DumpColumn) ([][]any, error) {
	order, err := dumpOrderClause(engine, columns)
	if err != nil {
		return nil, err
	}
	out := [][]any{}
	for offset := 0; ; offset += MaxRowsPerBatch {
		query := "SELECT * FROM " + quoted + order + " LIMIT " + limitPlaceholder(engine, 1) +
			" OFFSET " + limitPlaceholder(engine, 2)
		rows, err := db.QueryContext(ctx, query, MaxRowsPerBatch, offset)
		if err != nil {
			return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
		}
		count, err := scanDumpRows(rows, columns, &out)
		closeErr := rows.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", closeErr)
		}
		if count < MaxRowsPerBatch {
			return out, nil
		}
	}
}

func scanDumpRows(rows *sql.Rows, columns []DumpColumn, out *[][]any) (int, error) {
	values := make([]any, len(columns))
	ptrs := make([]any, len(columns))
	for i := range values {
		ptrs[i] = &values[i]
	}
	count := 0
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return count, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
		}
		row := make([]any, len(columns))
		for i, col := range columns {
			row[i] = normalizeExportValue(col.Type, values[i])
		}
		*out = append(*out, row)
		count++
	}
	if err := rows.Err(); err != nil {
		return count, fail.Wrap(http.StatusBadGateway, "export_failed", "Export de la base de données impossible.", err)
	}
	return count, nil
}

func dumpOrderClause(engine Engine, columns []DumpColumn) (string, error) {
	parts := []string{}
	for _, col := range columns {
		if !col.PrimaryKey {
			continue
		}
		quoted, err := quoteIdent(engine, col.Name)
		if err != nil {
			return "", errInvalidDumpColumn
		}
		parts = append(parts, quoted)
	}
	if len(parts) == 0 {
		if engine == EngineSQLite {
			return " ORDER BY rowid", nil
		}
		for i := range columns {
			parts = append(parts, strconv.Itoa(i+1))
		}
	}
	if len(parts) == 0 {
		return "", nil
	}
	return " ORDER BY " + strings.Join(parts, ", "), nil
}

func limitPlaceholder(engine Engine, position int) string {
	if engine == EnginePostgres {
		return "$" + strconv.Itoa(position)
	}
	return "?"
}

// applyDump validates the envelope, prepares the target database and writes
// every table in its own transaction, one MaxRowsPerBatch batch at a time.
func applyDump(ctx context.Context, c Connection, dump Dump, target, mode, confirmName string) error {
	if dump.Format != DumpFormat {
		return errDumpFormat
	}
	if mode == "" {
		mode = "create"
	}
	if mode != "create" && mode != "overwrite" {
		return errInvalidImportMode
	}
	if err := validateDatabaseName(target); err != nil {
		return err
	}
	if systemDatabase(c.Engine, target) {
		return errSystemDatabase
	}
	if mode == "overwrite" && confirmName != target {
		return errConfirmationMismatch
	}
	if err := validateDump(c.Engine, dump); err != nil {
		return err
	}

	if mode == "overwrite" {
		if err := dropDatabase(ctx, c, target); err != nil && !errors.Is(err, errDatabaseNotFound) {
			return err
		}
	}
	if err := createDatabase(ctx, c, target); err != nil {
		return err
	}

	db, err := openEngineDB(ctx, c, target, false)
	if err != nil {
		return err
	}
	defer db.Close()
	for _, table := range dump.Tables {
		if err := applyDumpTable(ctx, db, c.Engine, table); err != nil {
			return err
		}
	}
	return nil
}

func validateDump(engine Engine, dump Dump) error {
	seenTables := map[string]struct{}{}
	for _, table := range dump.Tables {
		if _, err := quoteIdent(engine, table.Name); err != nil {
			return errInvalidDumpTable
		}
		if _, duplicate := seenTables[strings.ToLower(table.Name)]; duplicate {
			return errInvalidDumpTable
		}
		seenTables[strings.ToLower(table.Name)] = struct{}{}
		if len(table.Columns) == 0 {
			return errInvalidDumpTable
		}
		if len(table.Columns) > MaxRowsPerBatch {
			return errDumpBatchTooLarge
		}
		seenColumns := map[string]struct{}{}
		for _, col := range table.Columns {
			if _, err := quoteIdent(engine, col.Name); err != nil {
				return errInvalidDumpColumn
			}
			if _, ok := logicalTypeDDL(engine, col.Type); !ok {
				return errUnsupportedColumnType
			}
			key := strings.ToLower(col.Name)
			if _, duplicate := seenColumns[key]; duplicate {
				return errInvalidDumpColumn
			}
			seenColumns[key] = struct{}{}
		}
		pkIdxs := make([]int, 0, len(table.Columns))
		for i, col := range table.Columns {
			if col.PrimaryKey {
				if engine == EngineMySQL && (col.Type == "text" || col.Type == "blob") {
					return fail.New(http.StatusBadRequest, "unsupported_primary_key", "Une clé primaire texte ou binaire n'est pas prise en charge pour MySQL dans ce format.")
				}
				pkIdxs = append(pkIdxs, i)
			}
		}
		seenPK := map[string]struct{}{}
		for _, row := range table.Rows {
			if len(row) > MaxRowsPerBatch {
				return errDumpBatchTooLarge
			}
			if len(row) != len(table.Columns) {
				return errInvalidDumpColumn
			}
			// Convert every value now, before applyDump can drop the target:
			// an invalid base64 blob or an unparsable number must refuse the
			// whole dump while the existing database is still intact.
			values, err := dumpRowValues(table.Columns, row)
			if err != nil {
				return err
			}
			for i, col := range table.Columns {
				if !col.Nullable && values[i] == nil {
					return errInvalidDumpValue
				}
			}
			if len(pkIdxs) > 0 {
				keyParts := make([]string, 0, len(pkIdxs))
				for _, idx := range pkIdxs {
					if values[idx] == nil {
						return errInvalidDumpValue
					}
					b, err := json.Marshal(values[idx])
					if err != nil {
						return errInvalidDumpValue
					}
					keyParts = append(keyParts, string(b))
				}
				key := strings.Join(keyParts, "\x00")
				if _, exists := seenPK[key]; exists {
					return errInvalidDumpValue
				}
				seenPK[key] = struct{}{}
			}
		}
	}
	return nil
}

func applyDumpTable(ctx context.Context, db *sql.DB, engine Engine, table DumpTable) error {
	quotedTable, err := quoteIdent(engine, table.Name)
	if err != nil {
		return errInvalidDumpTable
	}

	pkCount := 0
	for _, col := range table.Columns {
		if col.PrimaryKey {
			pkCount++
		}
	}
	defs := make([]string, 0, len(table.Columns)+1)
	for _, col := range table.Columns {
		// A composite key is emitted as one table-level constraint.
		if pkCount > 1 && col.PrimaryKey {
			col.PrimaryKey = false
		}
		def := columnDDL(engine, col)
		if def == "" {
			return errInvalidDumpColumn
		}
		defs = append(defs, def)
	}
	if pkCount > 1 {
		pkColumns := make([]string, 0, pkCount)
		for _, col := range table.Columns {
			if !col.PrimaryKey {
				continue
			}
			quoted, err := quoteIdent(engine, col.Name)
			if err != nil {
				return errInvalidDumpColumn
			}
			pkColumns = append(pkColumns, quoted)
		}
		defs = append(defs, "PRIMARY KEY ("+strings.Join(pkColumns, ", ")+")")
	}
	create := "CREATE TABLE " + quotedTable + " (" + strings.Join(defs, ", ") + ")"
	if _, err := db.ExecContext(ctx, create); err != nil {
		return fail.Wrap(http.StatusBadGateway, "import_failed", "Import de la base de données impossible.", err)
	}
	if len(table.Rows) == 0 {
		return nil
	}

	columnNames := make([]string, len(table.Columns))
	for i, col := range table.Columns {
		quoted, err := quoteIdent(engine, col.Name)
		if err != nil {
			return errInvalidDumpColumn
		}
		columnNames[i] = quoted
	}
	insert := "INSERT INTO " + quotedTable + " (" + strings.Join(columnNames, ", ") +
		") VALUES (" + valuePlaceholders(engine, len(columnNames)) + ")"

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fail.Wrap(http.StatusBadGateway, "import_failed", "Import de la base de données impossible.", err)
	}
	defer tx.Rollback()
	for start := 0; start < len(table.Rows); start += MaxRowsPerBatch {
		end := start + MaxRowsPerBatch
		if end > len(table.Rows) {
			end = len(table.Rows)
		}
		for _, row := range table.Rows[start:end] {
			values, err := dumpRowValues(table.Columns, row)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, insert, values...); err != nil {
				return fail.Wrap(http.StatusBadGateway, "import_failed", "Import de la base de données impossible.", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fail.Wrap(http.StatusBadGateway, "import_failed", "Import de la base de données impossible.", err)
	}
	return nil
}

func valuePlaceholders(engine Engine, count int) string {
	parts := make([]string, count)
	for i := range parts {
		if engine == EnginePostgres {
			parts[i] = "$" + strconv.Itoa(i+1)
		} else {
			parts[i] = "?"
		}
	}
	return strings.Join(parts, ", ")
}

func dumpRowValues(columns []DumpColumn, row []any) ([]any, error) {
	values := make([]any, len(columns))
	for i, col := range columns {
		value, err := dumpValue(col.Type, row[i])
		if err != nil {
			return nil, err
		}
		values[i] = value
	}
	return values, nil
}

// dumpValue converts one JSON-decoded value to the Go type the driver expects.
// In particular, blobs arrive as base64 strings and become []byte.
func dumpValue(logical string, value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	switch logical {
	case logicalBlob:
		switch v := value.(type) {
		case []byte:
			return v, nil
		case string:
			decoded, err := base64.StdEncoding.DecodeString(v)
			if err != nil {
				return nil, fail.Wrap(http.StatusBadRequest, "invalid_dump_value", "Valeur binaire du dump invalide.", err)
			}
			return decoded, nil
		default:
			return nil, errInvalidDumpValue
		}
	case logicalBool:
		switch v := value.(type) {
		case bool:
			return v, nil
		case int64:
			return v != 0, nil
		case float64:
			return v != 0, nil
		case string:
			return v != "" && v != "0" && !strings.EqualFold(v, "false"), nil
		default:
			return nil, errInvalidDumpValue
		}
	case logicalInt, logicalBigint:
		switch v := value.(type) {
		case int64:
			return v, nil
		case int:
			return int64(v), nil
		case float64:
			return int64(v), nil
		case json.Number:
			i, err := v.Int64()
			if err != nil {
				return nil, errInvalidDumpValue
			}
			return i, nil
		case string:
			i, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return nil, errInvalidDumpValue
			}
			return i, nil
		default:
			return nil, errInvalidDumpValue
		}
	case logicalReal:
		switch v := value.(type) {
		case float64:
			return v, nil
		case int64:
			return float64(v), nil
		case int:
			return float64(v), nil
		case json.Number:
			f, err := v.Float64()
			if err != nil {
				return nil, errInvalidDumpValue
			}
			return f, nil
		case string:
			f, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return nil, errInvalidDumpValue
			}
			return f, nil
		default:
			return nil, errInvalidDumpValue
		}
	case logicalText, logicalTimestamp:
		switch v := value.(type) {
		case string:
			return v, nil
		case []byte:
			return string(v), nil
		case time.Time:
			return v.Format(time.RFC3339Nano), nil
		default:
			return nil, errInvalidDumpValue
		}
	default:
		return nil, errUnsupportedColumnType
	}
}

// normalizeExportValue makes exports stable and portable: blobs are copied,
// driver []byte text becomes a string, bools become Go bools and timestamps
// become RFC3339 strings.
func normalizeExportValue(logical string, value any) any {
	switch logical {
	case logicalBlob:
		switch v := value.(type) {
		case []byte:
			return append([]byte(nil), v...)
		case string:
			return []byte(v)
		}
	case logicalText, logicalTimestamp:
		switch v := value.(type) {
		case []byte:
			return string(v)
		case time.Time:
			return v.Format(time.RFC3339Nano)
		}
	case logicalBool:
		switch v := value.(type) {
		case int64:
			return v != 0
		case float64:
			return v != 0
		case []byte:
			return boolFromString(string(v))
		case string:
			return boolFromString(v)
		}
	case logicalInt, logicalBigint:
		switch v := value.(type) {
		case float64:
			return int64(v)
		case []byte:
			if i, err := strconv.ParseInt(string(v), 10, 64); err == nil {
				return i
			}
		}
	case logicalReal:
		switch v := value.(type) {
		case int64:
			return float64(v)
		case []byte:
			if f, err := strconv.ParseFloat(string(v), 64); err == nil {
				return f
			}
		}
	}
	return value
}

func boolFromString(value string) bool {
	return value != "" && value != "0" && !strings.EqualFold(value, "false")
}

func sqliteLogicalType(declared string) string {
	t := strings.ToUpper(strings.TrimSpace(declared))
	switch {
	case t == "":
		return logicalText
	case strings.Contains(t, "BIGINT"):
		return logicalBigint
	case strings.Contains(t, "BOOL"):
		return logicalBool
	case strings.Contains(t, "TIMESTAMP"), strings.Contains(t, "DATETIME"), strings.Contains(t, "DATE"):
		return logicalTimestamp
	case strings.Contains(t, "BLOB"):
		return logicalBlob
	case strings.Contains(t, "INT"):
		return logicalInt
	case strings.Contains(t, "REAL"), strings.Contains(t, "FLOA"), strings.Contains(t, "DOUB"),
		strings.Contains(t, "NUM"), strings.Contains(t, "DEC"):
		return logicalReal
	default:
		return logicalText
	}
}

func mysqlLogicalType(dataType, columnType string) string {
	switch strings.ToLower(dataType) {
	case "tinyint":
		if strings.HasPrefix(strings.ToLower(columnType), "tinyint(1)") {
			return logicalBool
		}
		return logicalInt
	case "smallint", "mediumint", "int", "integer", "year":
		return logicalInt
	case "bigint":
		return logicalBigint
	case "float", "double", "decimal", "numeric", "real":
		return logicalReal
	case "blob", "tinyblob", "mediumblob", "longblob", "binary", "varbinary":
		return logicalBlob
	case "date", "datetime", "timestamp", "time":
		return logicalTimestamp
	default:
		return logicalText
	}
}

func postgresLogicalType(dataType string) string {
	switch strings.ToLower(dataType) {
	case "smallint", "integer", "int", "int2", "int4":
		return logicalInt
	case "bigint", "int8":
		return logicalBigint
	case "real", "double precision", "numeric", "decimal", "float4", "float8":
		return logicalReal
	case "bytea":
		return logicalBlob
	case "boolean", "bool":
		return logicalBool
	case "timestamp without time zone", "timestamp with time zone", "timestamp",
		"date", "time without time zone", "time with time zone", "time":
		return logicalTimestamp
	default:
		return logicalText
	}
}
