package proxy

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"jarvis.local/core/internal/project"
)

// buildCaddyfile renders the Caddyfile. Every domain is validated again here:
// an invalid or foreign domain never reaches Caddy.
func buildCaddyfile(cfg Config, projects []project.Project, httpPort, httpsPort int) string {
	bind := cfg.Bind
	if bind == "" {
		bind = "127.0.0.1"
	}
	var b strings.Builder
	b.WriteString("{\n")
	b.WriteString("\tadmin off\n")
	b.WriteString("\tpersist_config off\n")
	b.WriteString("\tskip_install_trust\n")
	b.WriteString("\tlocal_certs\n")
	b.WriteString("\tstorage file_system {\n")
	b.WriteString("\t\troot " + strconv.Quote(filepath.Join(cfg.DataDir, "caddy")) + "\n")
	b.WriteString("\t}\n")
	fmt.Fprintf(&b, "\thttp_port %d\n", httpPort)
	fmt.Fprintf(&b, "\thttps_port %d\n", httpsPort)
	b.WriteString("\tlog {\n")
	b.WriteString("\t\toutput file " + strconv.Quote(filepath.Join(cfg.DataDir, "caddy.log")) + " {\n")
	b.WriteString("\t\t\troll_size 5MiB\n")
	b.WriteString("\t\t\troll_keep 2\n")
	b.WriteString("\t\t}\n")
	b.WriteString("\t\tlevel ERROR\n")
	b.WriteString("\t}\n")
	b.WriteString("}\n\n")

	for _, p := range projects {
		if project.ValidateDomain(p.Domain, cfg.DomainSuffix) != nil {
			continue
		}
		if p.Port < 1 || p.Port > 65535 {
			continue
		}
		fmt.Fprintf(&b, "https://%s {\n", p.Domain)
		fmt.Fprintf(&b, "\tbind %s\n", bind)
		fmt.Fprintf(&b, "\treverse_proxy 127.0.0.1:%d\n", p.Port)
		b.WriteString("}\n\n")
	}
	return b.String()
}
