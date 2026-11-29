package project

import "testing"

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"Mon Projet":            "mon-projet",
		"Café de l'été":         "cafe-de-l-ete",
		"  --Projet--  ":        "projet",
		"Projet_42":             "projet-42",
		"Étude & Développement": "etude-developpement",
		"---":                   "projet",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Fatalf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDomainFor(t *testing.T) {
	if got := DomainFor("Mon Projet", "mg"); got != "mon-projet.mg" {
		t.Fatalf("got %q", got)
	}
	if got := DomainFor("Mon Projet", ".mg"); got != "mon-projet.mg" {
		t.Fatalf("got %q", got)
	}
}

func TestValidateDomain(t *testing.T) {
	valid := []string{"demo.mg", "mon-projet.mg", "a.b.mg"}
	for _, d := range valid {
		if err := ValidateDomain(d, "mg"); err != nil {
			t.Fatalf("%q should be valid: %v", d, err)
		}
	}
	invalid := []string{"", "Demo.mg", "demo..mg", "demo.com", "demo mg", "-demo.mg", "demo-.mg"}
	for _, d := range invalid {
		if err := ValidateDomain(d, "mg"); err == nil {
			t.Fatalf("%q should be invalid", d)
		}
	}
}
