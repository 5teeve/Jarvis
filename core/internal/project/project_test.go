package project

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInfer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		files   []string
		typ     Type
		command string
	}{
		{name: "laravel", files: []string{"artisan", "composer.json", "package.json"}, typ: TypePHP, command: "php artisan serve --host=127.0.0.1 --port=$PORT"},
		{name: "php-public", files: []string{"public/index.php", "composer.json"}, typ: TypePHP, command: "php -S 127.0.0.1:$PORT -t public"},
		{name: "php-root", files: []string{"index.php"}, typ: TypePHP, command: "php -S 127.0.0.1:$PORT"},
		{name: "maven", files: []string{"pom.xml", "package.json"}, typ: TypeJava, command: "mvn spring-boot:run"},
		{name: "mvnw", files: []string{"mvnw", "pom.xml"}, typ: TypeJava, command: "./mvnw spring-boot:run"},
		{name: "gradle", files: []string{"build.gradle", "gradlew"}, typ: TypeJava, command: "./gradlew bootRun"},
		{name: "node-dev", files: []string{"package.json"}, typ: TypeNode, command: "npm run dev"},
		{name: "empty", files: nil, typ: TypeOther, command: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, rel := range tc.files {
				path := filepath.Join(dir, rel)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				body := []byte{}
				if rel == "package.json" {
					body = []byte(`{"scripts":{"dev":"vite"}}`)
				}
				if err := os.WriteFile(path, body, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got := Infer(dir)
			if got.Name != filepath.Base(dir) || got.Type != tc.typ || got.Command != tc.command {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestNodeFallsBackToStart(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"start":"node server.js"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Infer(dir)
	if got.Type != TypeNode || got.Command != "npm start" {
		t.Fatalf("got %+v", got)
	}
}

func TestValidateEnvRejectsPort(t *testing.T) {
	if err := ValidateEnv(map[string]string{"PORT": "1"}); err == nil {
		t.Fatal("expected error")
	}
	if err := ValidateEnv(map[string]string{"FOO": "bar"}); err != nil {
		t.Fatal(err)
	}
}
