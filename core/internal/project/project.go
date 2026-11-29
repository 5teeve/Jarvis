// Package project describes a project sheet and how it is inferred from a folder.
package project

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"jarvis.local/core/internal/fail"
)

// Type is the runtime family of a project. Runtimes themselves are not installed.
type Type string

const (
	TypePHP   Type = "php"
	TypeNode  Type = "node"
	TypeJava  Type = "java"
	TypeOther Type = "other"
)

// Status is the live lifecycle state. It is not stored as the source of truth.
type Status string

const (
	StatusStopped  Status = "stopped"
	StatusStarting Status = "starting"
	StatusRunning  Status = "running"
	StatusError    Status = "error"
)

// ValidType reports whether t is one of the four sheet types.
func ValidType(t Type) bool {
	switch t {
	case TypePHP, TypeNode, TypeJava, TypeOther:
		return true
	default:
		return false
	}
}

// Project is the persisted sheet (F1).
type Project struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Dir       string            `json:"dir"`
	Type      Type              `json:"type"`
	Command   string            `json:"command"`
	Env       map[string]string `json:"env"`
	Port      int               `json:"port"`
	Domain    string            `json:"domain"`
	CreatedAt time.Time         `json:"createdAt"`
	UpdatedAt time.Time         `json:"updatedAt"`
}

// View is a sheet plus the live status maintained by the supervisor (F2).
type View struct {
	Project
	Status    Status     `json:"status"`
	PID       int        `json:"pid,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	ExitCode  *int       `json:"exitCode,omitempty"`
	LastError string     `json:"lastError,omitempty"`
}

// CreateRequest is the body of POST /api/projects. Only Dir is required.
type CreateRequest struct {
	Dir     string            `json:"dir"`
	Name    *string           `json:"name"`
	Type    *string           `json:"type"`
	Command *string           `json:"command"`
	Env     map[string]string `json:"env"`
	Port    *int              `json:"port"`
	Domain  *string           `json:"domain"`
}

// UpdateRequest is the body of PATCH /api/projects/{id}. Absent fields stay.
type UpdateRequest struct {
	Name    *string            `json:"name"`
	Dir     *string            `json:"dir"`
	Type    *string            `json:"type"`
	Command *string            `json:"command"`
	Env     *map[string]string `json:"env"`
	Port    *int               `json:"port"`
	Domain  *string            `json:"domain"`
}

// Suggestion is what the folder implies when the operator only gives a path.
type Suggestion struct {
	Name    string
	Type    Type
	Command string
}

// Infer reads markers in dir. It does not fail when nothing matches:
// the type is then "other" and the command is left empty.
func Infer(dir string) Suggestion {
	name := filepath.Base(dir)
	if name == "." || name == string(filepath.Separator) || name == "" {
		name = "projet"
	}
	s := Suggestion{Name: name, Type: TypeOther}
	switch {
	case exists(dir, "artisan"):
		s.Type = TypePHP
		s.Command = "php artisan serve --host=127.0.0.1 --port=$PORT"
	case exists(dir, "composer.json"), exists(dir, "index.php"), exists(dir, "public/index.php"):
		s.Type = TypePHP
		s.Command = phpServe(dir)
	case exists(dir, "pom.xml"), exists(dir, "mvnw"):
		s.Type = TypeJava
		s.Command = javaMaven(dir)
	case exists(dir, "build.gradle"), exists(dir, "build.gradle.kts"), exists(dir, "gradlew"):
		s.Type = TypeJava
		s.Command = javaGradle(dir)
	case exists(dir, "package.json"):
		s.Type = TypeNode
		s.Command = nodeCommand(dir)
	}
	return s
}

func phpServe(dir string) string {
	if exists(dir, "public/index.php") || (exists(dir, "public") && !exists(dir, "index.php")) {
		return "php -S 127.0.0.1:$PORT -t public"
	}
	return "php -S 127.0.0.1:$PORT"
}

func javaMaven(dir string) string {
	if exists(dir, "mvnw") {
		return "./mvnw spring-boot:run"
	}
	return "mvn spring-boot:run"
}

func javaGradle(dir string) string {
	if exists(dir, "gradlew") {
		return "./gradlew bootRun"
	}
	return "gradle bootRun"
}

func nodeCommand(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return "npm start"
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
		Main    string            `json:"main"`
	}
	if json.Unmarshal(b, &pkg) != nil {
		return "npm start"
	}
	if _, ok := pkg.Scripts["dev"]; ok {
		return "npm run dev"
	}
	if _, ok := pkg.Scripts["start"]; ok {
		return "npm start"
	}
	if pkg.Main != "" {
		return "node " + shellWord(pkg.Main)
	}
	if exists(dir, "index.js") {
		return "node index.js"
	}
	return "npm start"
}

func shellWord(s string) string {
	if s == "" {
		return "''"
	}
	if strings.ContainsAny(s, " \t\n\"'$\\") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}

func exists(dir, rel string) bool {
	st, err := os.Stat(filepath.Join(dir, rel))
	if err != nil {
		return false
	}
	if rel == "public" {
		return st.IsDir()
	}
	return true
}

// ValidateName checks the sheet name.
func ValidateName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return fail.New(http.StatusBadRequest, "name_invalid", "Nom invalide.")
	}
	for _, r := range name {
		if r < 0x20 {
			return fail.New(http.StatusBadRequest, "name_invalid", "Nom invalide.")
		}
	}
	return nil
}

// ValidateCommand checks a launch command. An empty command is allowed on the
// sheet; starting is what requires one.
func ValidateCommand(command string) error {
	if len(command) > 4000 || strings.ContainsRune(command, 0) {
		return fail.New(http.StatusBadRequest, "command_invalid", "La commande est invalide.")
	}
	return nil
}

// ValidateEnv checks keys and values stored on the sheet.
// PORT and SERVER_PORT are reserved and injected from the assigned port.
func ValidateEnv(env map[string]string) error {
	for k, v := range env {
		if k == "PORT" || k == "SERVER_PORT" {
			return fail.New(http.StatusBadRequest, "env_invalid", "PORT et SERVER_PORT sont réservés : ils prennent le port attribué au projet.")
		}
		if !validEnvKey(k) || len(v) > 32*1024 || strings.ContainsRune(v, 0) {
			return fail.New(http.StatusBadRequest, "env_invalid", "Variables d'environnement invalides.")
		}
	}
	return nil
}

func validEnvKey(k string) bool {
	if k == "" || len(k) > 128 {
		return false
	}
	for i, r := range k {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r == '_':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
