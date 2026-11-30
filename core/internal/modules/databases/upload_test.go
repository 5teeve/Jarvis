package databases

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"testing"
	"time"

	"jarvis.local/core/internal/fail"
)

func TestChunkedUploadAssembly(t *testing.T) {
	h := newFakeHost(t)
	s, err := newUploadSession(h)
	if err != nil {
		t.Fatal(err)
	}
	if s.ID == "" || s.Path == "" || s.Size != 0 {
		t.Fatalf("session initiale inattendue : %+v", s)
	}
	if time.Until(s.Expires) <= 23*time.Hour || time.Until(s.Expires) > 24*time.Hour {
		t.Fatalf("expiration inattendue : %v", s.Expires)
	}

	chunks := [][]byte{
		bytes.Repeat([]byte("a"), ChunkSize),
		bytes.Repeat([]byte("b"), ChunkSize),
		bytes.Repeat([]byte("c"), 100),
	}
	want := bytes.Join(chunks, nil)
	for _, chunk := range chunks {
		if err := appendChunk(h, &s, chunk); err != nil {
			t.Fatal(err)
		}
	}
	if s.Size != int64(len(want)) {
		t.Fatalf("taille assemblée = %d, voulue %d", s.Size, len(want))
	}
	got, err := os.ReadFile(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("contenu assemblé incorrect : %x… / %x…",
			sha256.Sum256(got), sha256.Sum256(want))
	}

	oversized := bytes.Repeat([]byte("z"), ChunkSize+1)
	if err := appendChunk(h, &s, oversized); err == nil {
		t.Fatal("tranche supérieure à 512 Ko acceptée")
	}
	if s.Size != int64(len(want)) {
		t.Fatalf("tranche refusée mais taille modifiée : %d", s.Size)
	}
	got, err = os.ReadFile(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("tranche refusée mais fichier modifié")
	}

	found, ok := findUploadSession(h, s.ID)
	if !ok || found.Path != s.Path || found.Size != s.Size {
		t.Fatalf("session introuvable ou inexacte : %+v, %v", found, ok)
	}

	cleanupUploads(h, time.Now(), 0)
	if _, err := os.Stat(s.Path); !os.IsNotExist(err) {
		t.Fatalf("fichier de session non nettoyé : %v", err)
	}
	if _, ok := findUploadSession(h, s.ID); ok {
		t.Fatal("session nettoyée toujours trouvable")
	}
}

func TestFindUploadSessionIgnoresExpired(t *testing.T) {
	h := newFakeHost(t)
	s, err := newUploadSession(h)
	if err != nil {
		t.Fatal(err)
	}
	stale := s
	stale.Expires = time.Now().Add(-time.Minute)
	uploadSessions.Store(s.ID, stale)

	if _, ok := findUploadSession(h, s.ID); ok {
		t.Fatal("session expirée renvoyée")
	}
	if _, err := os.Stat(s.Path); !os.IsNotExist(err) {
		t.Fatalf("fichier expiré non supprimé : %v", err)
	}
}

func TestStopCleansExpiredUploads(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	m := New()
	if err := m.Start(ctx, h); err != nil {
		t.Fatal(err)
	}
	stale, err := newUploadSession(h)
	if err != nil {
		t.Fatal(err)
	}
	expired := stale
	expired.Expires = time.Now().Add(-time.Minute)
	uploadSessions.Store(stale.ID, expired)
	fresh, err := newUploadSession(h)
	if err != nil {
		t.Fatal(err)
	}

	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale.Path); !os.IsNotExist(err) {
		t.Fatalf("session expirée conservée après Stop : %v", err)
	}
	if _, err := os.Stat(fresh.Path); err != nil {
		t.Fatalf("session valide supprimée par Stop : %v", err)
	}
}

func TestUploadedDumpApplies(t *testing.T) {
	ctx := context.Background()
	source := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := createDatabase(ctx, source, "src"); err != nil {
		t.Fatal(err)
	}
	execTestSQL(t, source, "src", `CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT NOT NULL)`)
	execTestSQL(t, source, "src", `INSERT INTO items (id, label) VALUES (1, 'premier'), (2, 'deuxième')`)
	dump, err := exportDump(ctx, source, "src")
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(dump)
	if err != nil {
		t.Fatal(err)
	}

	h := newFakeHost(t)
	s, err := newUploadSession(h)
	if err != nil {
		t.Fatal(err)
	}
	for start := 0; start < len(encoded); start += ChunkSize {
		end := start + ChunkSize
		if end > len(encoded) {
			end = len(encoded)
		}
		if err := appendChunk(h, &s, encoded[start:end]); err != nil {
			t.Fatal(err)
		}
	}
	assembled, err := readDumpFile(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if assembled.Format != DumpFormat || len(assembled.Tables) != 1 {
		t.Fatalf("dump assemblé inattendu : %+v", assembled)
	}

	target := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := applyDump(ctx, target, assembled, "dst", "create", ""); err != nil {
		t.Fatal(err)
	}
	rows := queryTestRows(t, target, "dst", `SELECT id, label FROM items ORDER BY id`)
	if len(rows) != 2 || rows[0][1] != "premier" || rows[1][1] != "deuxième" {
		t.Fatalf("lignes importées inattendues : %#v", rows)
	}
}

func TestReadDumpFileRejectsInvalidFormatAndOversize(t *testing.T) {
	dir := t.TempDir()
	badPath := dir + "/bad.json"
	if err := os.WriteFile(badPath, []byte(`{"format":"autre","tables":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := readDumpFile(badPath)
	fe, ok := fail.As(err)
	if !ok || fe.Code != "invalid_dump_format" {
		t.Fatalf("format invalide : %v", err)
	}

	bigPath := dir + "/big.json"
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxDumpBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	_, err = readDumpFile(bigPath)
	fe, ok = fail.As(err)
	if !ok || fe.Code != "dump_too_large" {
		t.Fatalf("dump trop gros : %v", err)
	}
}
