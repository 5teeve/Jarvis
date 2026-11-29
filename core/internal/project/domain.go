package project

import (
	"net/http"
	"regexp"
	"strings"

	"jarvis.local/core/internal/fail"
)

const maxDomainLen = 253

var domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

var accents = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ä", "a", "ã", "a", "å", "a",
	"ç", "c",
	"è", "e", "é", "e", "ê", "e", "ë", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i",
	"ñ", "n",
	"ò", "o", "ó", "o", "ô", "o", "ö", "o", "õ", "o",
	"ù", "u", "ú", "u", "û", "u", "ü", "u",
	"ý", "y", "ÿ", "y",
	"œ", "oe", "æ", "ae",
)

// Slug turns a project name into a DNS label: lowercase ASCII letters and
// digits, single dashes between words, at most 40 characters.
func Slug(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = accents.Replace(s)
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = strings.TrimRight(out[:40], "-")
	}
	if out == "" {
		return "projet"
	}
	return out
}

// DomainFor builds the default domain of a project name for a suffix.
func DomainFor(name, suffix string) string {
	suffix = strings.TrimPrefix(strings.TrimSpace(suffix), ".")
	if suffix == "" {
		return Slug(name)
	}
	return Slug(name) + "." + suffix
}

// ValidateDomain checks the full hostname and that it belongs to suffix.
func ValidateDomain(domain, suffix string) error {
	invalid := fail.New(http.StatusBadRequest, "domain_invalid", "Domaine invalide.")
	if len(domain) == 0 || len(domain) > maxDomainLen || !domainPattern.MatchString(domain) {
		return invalid
	}
	suffix = strings.TrimPrefix(strings.TrimSpace(suffix), ".")
	if suffix != "" && !strings.HasSuffix(domain, "."+suffix) {
		return fail.New(http.StatusBadRequest, "domain_suffix", "Le domaine doit se terminer par ."+suffix+".")
	}
	return nil
}
