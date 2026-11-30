// Package core wires storage, process supervision and the HTTP API.
package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"jarvis.local/core/internal/api"
	"jarvis.local/core/internal/config"
	"jarvis.local/core/internal/event"
	"jarvis.local/core/internal/fail"
	"jarvis.local/core/internal/module"
	"jarvis.local/core/internal/proc"
	"jarvis.local/core/internal/project"
	"jarvis.local/core/internal/proxy"
	"jarvis.local/core/internal/store"
	"jarvis.local/core/internal/terminal"
	"jarvis.local/core/internal/token"
	"jarvis.local/core/internal/version"
)

// App is the running core.
type App struct {
	cfg     config.Config
	log     *slog.Logger
	store   *store.Store
	bus     *event.Bus
	sup     *proc.Supervisor
	token   string
	modules []module.Module
	proxy   *proxy.Manager
	dnsPath string
	mu      sync.Mutex
}

// Open prepares the data directory, adopts leftover processes and starts modules.
func Open(cfg config.Config, log *slog.Logger, modules []module.Module) (*App, error) {
	if log == nil {
		log = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	abs, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	cfg.DataDir = abs
	cfg.DomainSuffix = strings.TrimPrefix(strings.TrimSpace(cfg.DomainSuffix), ".")
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "logs"), 0o700); err != nil {
		return nil, err
	}
	tok, err := token.LoadOrCreate(filepath.Join(cfg.DataDir, "token"))
	if err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "jarvis.db"))
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(filepath.Join(cfg.DataDir, "jarvis.db"), 0o600)
	bus := event.NewBus()
	sup := proc.NewSupervisor(cfg.DataDir, cfg.StopGrace, st, bus, log)
	if err := sup.Reconcile(); err != nil {
		_ = st.Close()
		return nil, err
	}
	seen := map[string]struct{}{}
	for _, m := range modules {
		if m == nil || !module.ValidID(m.ID()) {
			_ = st.Close()
			return nil, fmt.Errorf("identifiant de module invalide")
		}
		if _, ok := seen[m.ID()]; ok {
			_ = st.Close()
			return nil, fmt.Errorf("module %s enregistré deux fois", m.ID())
		}
		seen[m.ID()] = struct{}{}
	}
	app := &App{
		cfg:     cfg,
		log:     log,
		store:   st,
		bus:     bus,
		sup:     sup,
		token:   tok,
		modules: modules,
		dnsPath: filepath.Join(cfg.DataDir, "dnsmasq", "jarvis.conf"),
	}
	if err := app.ensureDomains(); err != nil {
		_ = sup.Shutdown(context.Background())
		_ = st.Close()
		return nil, err
	}
	var started []module.Module
	for _, m := range modules {
		if err := m.Start(context.Background(), app); err != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			for i := len(started) - 1; i >= 0; i-- {
				_ = started[i].Stop(ctx)
			}
			cancel()
			_ = sup.Shutdown(context.Background())
			_ = st.Close()
			return nil, err
		}
		started = append(started, m)
	}
	if cfg.Proxy {
		app.proxy = proxy.New(proxy.Config{
			DataDir:      cfg.DataDir,
			Bind:         cfg.ProxyBind,
			DomainSuffix: cfg.DomainSuffix,
			HTTPPort:     cfg.HTTPPort,
			HTTPSPort:    cfg.HTTPSPort,
		}, log)
	}
	if err := app.syncProxy(); err != nil {
		log.Error("synchronisation locale", "err", err)
	}
	return app, nil
}

// Token is the local API bearer token.
func (a *App) Token() string { return a.token }

// DataDir implements module.Host.
func (a *App) DataDir() string { return a.cfg.DataDir }

// Logger implements module.Host.
func (a *App) Logger() *slog.Logger { return a.log }

// DB implements module.Host.
func (a *App) DB() *sql.DB { return a.store.DB() }

// Handler is the HTTP API.
func (a *App) Handler() http.Handler {
	return api.New(api.Deps{
		Svc:     a,
		Token:   a.token,
		Log:     a.log,
		Modules: a.modules,
		Version: version.Version,
	})
}

// Run listens until ctx is cancelled, then stops projects and the database.
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           a.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case err := <-errCh:
		if a.proxy != nil {
			_ = a.proxy.Close()
		}
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shCtx, cancel := context.WithTimeout(context.Background(), a.cfg.StopGrace+3*time.Second)
		defer cancel()
		if err := a.sup.Shutdown(shCtx); err != nil {
			a.log.Error("arrêt des projets", "err", err)
		}
		if err := srv.Shutdown(shCtx); err != nil {
			a.log.Error("arrêt http", "err", err)
		}
		for i := len(a.modules) - 1; i >= 0; i-- {
			if err := a.modules[i].Stop(shCtx); err != nil {
				a.log.Error("arrêt module", "id", a.modules[i].ID(), "err", err)
			}
		}
		if a.proxy != nil {
			if err := a.proxy.Close(); err != nil {
				a.log.Error("arrêt proxy", "err", err)
			}
		}
		return a.store.Close()
	}
}

// Close stops projects, modules and the database. Used by tests and embedding.
func (a *App) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), a.cfg.StopGrace+3*time.Second)
	defer cancel()
	err := a.sup.Shutdown(ctx)
	for i := len(a.modules) - 1; i >= 0; i-- {
		if stopErr := a.modules[i].Stop(ctx); stopErr != nil && err == nil {
			err = stopErr
		}
	}
	if a.proxy != nil {
		if closeErr := a.proxy.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}
	if closeErr := a.store.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	return err
}

// List implements api.Service.
func (a *App) List(ctx context.Context) ([]project.View, error) {
	items, err := a.store.List()
	if err != nil {
		return nil, err
	}
	out := make([]project.View, 0, len(items))
	for _, p := range items {
		out = append(out, a.sup.View(p))
	}
	return out, nil
}

// ListDirectories implements api.Service.
func (a *App) ListDirectories(ctx context.Context, path string) (api.DirectoryListing, error) {
	_ = ctx
	if strings.TrimSpace(path) == "" {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			path = string(os.PathSeparator)
		} else {
			path = home
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return api.DirectoryListing{}, fail.New(httpStatusBadRequest, "dir_invalid", "Le chemin indiqué est invalide.")
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return api.DirectoryListing{}, fail.New(httpStatusNotFound, "dir_missing", "Le dossier demandé est introuvable.")
		}
		if errors.Is(err, fs.ErrPermission) {
			return api.DirectoryListing{}, fail.New(httpStatusForbidden, "dir_forbidden", "Accès au dossier refusé.")
		}
		return api.DirectoryListing{}, fail.New(httpStatusBadRequest, "dir_invalid", "Le chemin indiqué est invalide.")
	}
	if !info.IsDir() {
		return api.DirectoryListing{}, fail.New(httpStatusBadRequest, "dir_not_directory", "Le chemin indiqué n'est pas un dossier.")
	}
	raw, err := os.ReadDir(abs)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return api.DirectoryListing{}, fail.New(httpStatusForbidden, "dir_forbidden", "Accès au dossier refusé.")
		}
		return api.DirectoryListing{}, fail.New(httpStatusBadRequest, "dir_unreadable", "Le dossier ne peut pas être lu.")
	}
	entries := make([]api.DirectoryEntry, 0, len(raw))
	for _, entry := range raw {
		name := entry.Name()
		if name == "." || name == ".." {
			continue
		}
		full := filepath.Join(abs, name)
		isDir := entry.IsDir()
		if !isDir && entry.Type()&fs.ModeSymlink != 0 {
			if st, statErr := os.Stat(full); statErr == nil && st.IsDir() {
				isDir = true
			}
		}
		if !isDir {
			continue
		}
		entries = append(entries, api.DirectoryEntry{Name: name, Path: full})
	}
	sort.Slice(entries, func(i, j int) bool {
		li := strings.ToLower(entries[i].Name)
		lj := strings.ToLower(entries[j].Name)
		if li == lj {
			return entries[i].Name < entries[j].Name
		}
		return li < lj
	})
	var parent *string
	if dir := filepath.Dir(abs); dir != abs {
		parent = &dir
	}
	return api.DirectoryListing{Path: abs, Parent: parent, Entries: entries}, nil
}

// Get implements api.Service.
func (a *App) Get(ctx context.Context, id string) (project.View, error) {
	if err := checkID(id); err != nil {
		return project.View{}, err
	}
	p, err := a.store.Get(id)
	if err != nil {
		return project.View{}, err
	}
	return a.sup.View(p), nil
}

// Create implements api.Service.
func (a *App) Create(ctx context.Context, req project.CreateRequest) (project.View, error) {
	dir, err := cleanDir(req.Dir)
	if err != nil {
		return project.View{}, err
	}
	sug := project.Infer(dir)
	name := sug.Name
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	if err := project.ValidateName(name); err != nil {
		return project.View{}, err
	}
	typ := sug.Type
	if req.Type != nil {
		typ = project.Type(strings.TrimSpace(*req.Type))
		if !project.ValidType(typ) {
			return project.View{}, fail.New(httpStatusBadRequest, "type_invalid", "Type de projet inconnu.")
		}
	}
	command := sug.Command
	if req.Type != nil && typ != sug.Type && req.Command == nil {
		command = ""
	}
	if req.Command != nil {
		command = *req.Command
	}
	if err := project.ValidateCommand(command); err != nil {
		return project.View{}, err
	}
	env := req.Env
	if env == nil {
		env = map[string]string{}
	}
	if err := project.ValidateEnv(env); err != nil {
		return project.View{}, err
	}
	domain := ""
	if req.Domain != nil {
		domain = strings.TrimSpace(*req.Domain)
		if err := project.ValidateDomain(domain, a.cfg.DomainSuffix); err != nil {
			return project.View{}, err
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if taken, err := a.store.NameExists(name, ""); err != nil {
		return project.View{}, err
	} else if taken {
		return project.View{}, fail.New(httpStatusConflict, "name_taken", "Le nom est déjà utilisé.")
	}
	if domain != "" {
		taken, err := a.store.DomainExists(domain, "")
		if err != nil {
			return project.View{}, err
		}
		if taken {
			return project.View{}, fail.New(httpStatusConflict, "domain_taken", "Le domaine est déjà utilisé.")
		}
	} else {
		var err error
		domain, err = a.uniqueDomain(name)
		if err != nil {
			return project.View{}, err
		}
	}
	port, err := a.pickPort(req.Port)
	if err != nil {
		return project.View{}, err
	}
	p, err := a.store.Insert(project.Project{
		Name:    name,
		Dir:     dir,
		Type:    typ,
		Command: command,
		Env:     env,
		Port:    port,
		Domain:  domain,
	})
	if err != nil {
		return project.View{}, err
	}
	a.syncProxy()
	return a.sup.View(p), nil
}

// Update implements api.Service.
func (a *App) Update(ctx context.Context, id string, req project.UpdateRequest) (project.View, error) {
	if err := checkID(id); err != nil {
		return project.View{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	p, err := a.store.Get(id)
	if err != nil {
		return project.View{}, err
	}
	structural := req.Dir != nil || req.Command != nil || req.Env != nil || req.Port != nil
	if structural && a.sup.IsActive(id) {
		return project.View{}, fail.New(httpStatusConflict, "running", "Arrêtez le projet avant de modifier son dossier, sa commande, ses variables ou son port.")
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if err := project.ValidateName(name); err != nil {
			return project.View{}, err
		}
		if name != p.Name {
			taken, err := a.store.NameExists(name, id)
			if err != nil {
				return project.View{}, err
			}
			if taken {
				return project.View{}, fail.New(httpStatusConflict, "name_taken", "Le nom est déjà utilisé.")
			}
			p.Name = name
		}
	}
	if req.Type != nil {
		typ := project.Type(strings.TrimSpace(*req.Type))
		if !project.ValidType(typ) {
			return project.View{}, fail.New(httpStatusBadRequest, "type_invalid", "Type de projet inconnu.")
		}
		p.Type = typ
	}
	if req.Dir != nil {
		dir, err := cleanDir(*req.Dir)
		if err != nil {
			return project.View{}, err
		}
		p.Dir = dir
	}
	if req.Command != nil {
		if err := project.ValidateCommand(*req.Command); err != nil {
			return project.View{}, err
		}
		p.Command = *req.Command
	}
	if req.Env != nil {
		env := *req.Env
		if env == nil {
			env = map[string]string{}
		}
		if err := project.ValidateEnv(env); err != nil {
			return project.View{}, err
		}
		p.Env = env
	}
	if req.Port != nil && *req.Port != p.Port {
		port := *req.Port
		if port < a.cfg.PortMin || port > a.cfg.PortMax {
			return project.View{}, fail.New(httpStatusBadRequest, "port_out_of_range", "Le port est hors de la plage autorisée.")
		}
		used, err := a.store.UsedPorts()
		if err != nil {
			return project.View{}, err
		}
		if _, ok := used[port]; ok {
			return project.View{}, fail.New(httpStatusConflict, "port_in_use", fmt.Sprintf("Le port %d est déjà attribué à un autre projet.", port))
		}
		if !proc.PortFree(port) {
			return project.View{}, fail.New(httpStatusConflict, "port_in_use", fmt.Sprintf("Le port %d est déjà utilisé.", port))
		}
		p.Port = port
	}
	if req.Domain != nil {
		domain := strings.TrimSpace(*req.Domain)
		if err := project.ValidateDomain(domain, a.cfg.DomainSuffix); err != nil {
			return project.View{}, err
		}
		taken, err := a.store.DomainExists(domain, id)
		if err != nil {
			return project.View{}, err
		}
		if taken {
			return project.View{}, fail.New(httpStatusConflict, "domain_taken", "Le domaine est déjà utilisé.")
		}
		p.Domain = domain
	}
	if err := a.store.Save(p); err != nil {
		return project.View{}, err
	}
	saved, err := a.store.Get(id)
	if err != nil {
		return project.View{}, err
	}
	a.syncProxy()
	return a.sup.View(saved), nil
}

// Delete implements api.Service.
func (a *App) Delete(ctx context.Context, id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	if _, err := a.store.Get(id); err != nil {
		return err
	}
	if a.sup.IsActive(id) {
		return fail.New(httpStatusConflict, "running", "Arrêtez le projet avant de le supprimer.")
	}
	if err := a.store.Delete(id); err != nil {
		return err
	}
	a.sup.Forget(id)
	_ = os.Remove(filepath.Join(a.cfg.DataDir, "logs", id+".log"))
	_ = os.Remove(filepath.Join(a.cfg.DataDir, "logs", id+".log.1"))
	a.syncProxy()
	return nil
}

// Start implements api.Service.
func (a *App) Start(ctx context.Context, id string) (project.View, error) {
	p, err := a.must(id)
	if err != nil {
		return project.View{}, err
	}
	if err := a.sup.Start(ctx, p); err != nil {
		return project.View{}, err
	}
	return a.sup.View(p), nil
}

// Stop implements api.Service.
func (a *App) Stop(ctx context.Context, id string) (project.View, error) {
	p, err := a.must(id)
	if err != nil {
		return project.View{}, err
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), a.cfg.StopGrace+3*time.Second)
	defer cancel()
	if err := a.sup.Stop(stopCtx, id); err != nil {
		return project.View{}, err
	}
	return a.sup.View(p), nil
}

// Restart implements api.Service.
func (a *App) Restart(ctx context.Context, id string) (project.View, error) {
	p, err := a.must(id)
	if err != nil {
		return project.View{}, err
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), a.cfg.StopGrace+3*time.Second)
	defer cancel()
	if err := a.sup.Restart(stopCtx, p); err != nil {
		return project.View{}, err
	}
	fresh, err := a.store.Get(id)
	if err != nil {
		return project.View{}, err
	}
	return a.sup.View(fresh), nil
}

// Logs implements api.Service.
func (a *App) Logs(ctx context.Context, id string, after *int64, limit int) ([]event.LogLine, error) {
	if _, err := a.must(id); err != nil {
		return nil, err
	}
	return a.sup.Logs(id, after, limit), nil
}

// Sessions implements api.Service.
func (a *App) Sessions(ctx context.Context, id string, limit int) ([]store.Session, error) {
	if _, err := a.must(id); err != nil {
		return nil, err
	}
	return a.store.ListSessions(id, limit)
}

// Events implements api.Service.
func (a *App) Events() *event.Bus { return a.bus }

// Export implements api.Service.
func (a *App) Export(ctx context.Context) (io.ReadCloser, error) {
	dest := filepath.Join(a.cfg.DataDir, "export.tmp")
	if err := a.store.ExportTo(dest); err != nil {
		return nil, fail.Wrap(httpStatusInternal, "export_failed", "Export impossible.", err)
	}
	f, err := os.Open(dest)
	if err != nil {
		return nil, fail.Wrap(httpStatusInternal, "export_failed", "Export impossible.", err)
	}
	return &removeOnClose{File: f, path: dest}, nil
}

// Import implements api.Service.
func (a *App) Import(ctx context.Context, r io.Reader) error {
	if a.sup.AnyRunning() {
		return fail.New(httpStatusConflict, "projects_running", "Arrêtez les projets avant de restaurer une sauvegarde.")
	}
	dest := filepath.Join(a.cfg.DataDir, "import.tmp")
	_ = os.Remove(dest)
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fail.Wrap(httpStatusInternal, "import_failed", "Restauration impossible.", err)
	}
	_, copyErr := io.Copy(f, r)
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(dest)
		if copyErr != nil {
			return fail.New(httpStatusBadRequest, "invalid_backup", "Le fichier n'est pas une sauvegarde Jarvis valide.")
		}
		return fail.Wrap(httpStatusInternal, "import_failed", "Restauration impossible.", closeErr)
	}
	if err := validateSnapshot(dest); err != nil {
		_ = os.Remove(dest)
		return fail.New(httpStatusBadRequest, "invalid_backup", "Le fichier n'est pas une sauvegarde Jarvis valide.")
	}
	if err := a.store.Swap(dest); err != nil {
		return fail.Wrap(httpStatusInternal, "import_failed", "Restauration impossible.", err)
	}
	if err := a.store.CloseDangling("import"); err != nil {
		return err
	}
	a.sup.ResetMemory()
	if err := a.ensureDomains(); err != nil {
		return err
	}
	a.syncProxy()
	return nil
}

func (a *App) must(id string) (project.Project, error) {
	if err := checkID(id); err != nil {
		return project.Project{}, err
	}
	return a.store.Get(id)
}

// Terminal implements api.Service.
func (a *App) Terminal(ctx context.Context, id string, cols, rows uint16) (*terminal.Session, error) {
	p, err := a.must(id)
	if err != nil {
		return nil, err
	}
	return terminal.Start(terminal.Config{
		Dir:   p.Dir,
		Env:   proc.BuildEnv(p),
		Shell: terminal.DefaultShell(),
		Cols:  cols,
		Rows:  rows,
	})
}

// Info implements api.Service.
func (a *App) Info(ctx context.Context) (api.Info, error) {
	st := proxy.Status{
		Enabled:   false,
		HTTPPort:  a.cfg.HTTPPort,
		HTTPSPort: a.cfg.HTTPSPort,
		RootCA:    a.rootCAPath(),
	}
	if a.proxy != nil {
		st = a.proxy.Status()
	}
	return api.Info{
		Version:       version.Version,
		Listen:        a.cfg.Listen,
		DataDir:       a.cfg.DataDir,
		DomainSuffix:  a.cfg.DomainSuffix,
		HTTPPort:      st.HTTPPort,
		HTTPSPort:     st.HTTPSPort,
		Proxy:         st,
		DNSConfigPath: a.dnsPath,
	}, nil
}

// RootCA implements api.Service.
func (a *App) RootCA(ctx context.Context) ([]byte, error) {
	if a.proxy == nil {
		return nil, fail.New(httpStatusNotFound, "proxy_disabled", "Le proxy local est désactivé.")
	}
	return a.proxy.RootCA()
}

func (a *App) rootCAPath() string {
	return filepath.Join(a.cfg.DataDir, "caddy", "pki", "authorities", "local", "root.crt")
}

// ensureDomains fills or repairs the domain of legacy or imported projects:
// every stored domain must belong to the configured suffix before Caddy and
// dnsmasq ever see it.
func (a *App) ensureDomains() error {
	items, err := a.store.List()
	if err != nil {
		return err
	}
	for _, p := range items {
		if project.ValidateDomain(p.Domain, a.cfg.DomainSuffix) == nil {
			continue
		}
		domain, err := a.uniqueDomain(p.Name)
		if err != nil {
			return err
		}
		p.Domain = domain
		if err := a.store.Save(p); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) uniqueDomain(name string) (string, error) {
	base := project.Slug(name)
	suffix := strings.TrimPrefix(a.cfg.DomainSuffix, ".")
	for n := 1; n <= 10000; n++ {
		candidate := project.DomainFor(name, suffix)
		if n > 1 {
			candidate = fmt.Sprintf("%s-%d", base, n)
			if suffix != "" {
				candidate += "." + suffix
			}
		}
		exists, err := a.store.DomainExists(candidate, "")
		if err != nil {
			return "", err
		}
		if !exists {
			return candidate, nil
		}
	}
	return "", fail.New(httpStatusConflict, "domain_exhausted", "Aucun domaine libre pour ce projet.")
}

// syncProxy reloads Caddy from the stored sheets and refreshes the DNS file.
// A failure is logged and never undoes the mutation that triggered it.
func (a *App) syncProxy() error {
	items, err := a.store.List()
	if err != nil {
		a.log.Error("liste projets pour le proxy", "err", err)
		return err
	}
	if err := a.writeDNSConfig(items); err != nil {
		a.log.Error("configuration DNS", "err", err)
	}
	if a.proxy == nil {
		return nil
	}
	if err := a.proxy.Sync(items); err != nil {
		a.log.Error("synchronisation du proxy", "err", err)
		return err
	}
	return nil
}

// writeDNSConfig writes the dnsmasq fragment for every suffix in use.
func (a *App) writeDNSConfig(items []project.Project) error {
	seen := map[string]struct{}{}
	add := func(s string) {
		s = strings.TrimPrefix(strings.TrimSpace(s), ".")
		if validDNSSuffix(s) {
			seen[s] = struct{}{}
		}
	}
	add(a.cfg.DomainSuffix)
	for _, p := range items {
		if project.ValidateDomain(p.Domain, a.cfg.DomainSuffix) != nil {
			continue
		}
		if i := strings.IndexByte(p.Domain, '.'); i >= 0 && i+1 < len(p.Domain) {
			add(p.Domain[i+1:])
		}
	}
	suffixes := make([]string, 0, len(seen))
	for s := range seen {
		suffixes = append(suffixes, s)
	}
	sort.Strings(suffixes)

	var b strings.Builder
	b.WriteString("# Généré par Jarvis. Ne pas modifier à la main.\n")
	for _, s := range suffixes {
		fmt.Fprintf(&b, "address=/.%s/127.0.0.1\n", s)
		fmt.Fprintf(&b, "address=/.%s/::1\n", s)
	}
	if err := os.MkdirAll(filepath.Dir(a.dnsPath), 0o700); err != nil {
		return err
	}
	return os.WriteFile(a.dnsPath, []byte(b.String()), 0o600)
}

func validDNSSuffix(s string) bool {
	if s == "" || len(s) > 100 || strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "-") || strings.Contains(s, "..") {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-':
		default:
			return false
		}
	}
	return true
}

func (a *App) pickPort(explicit *int) (int, error) {
	used, err := a.store.UsedPorts()
	if err != nil {
		return 0, err
	}
	if explicit != nil {
		port := *explicit
		if port < a.cfg.PortMin || port > a.cfg.PortMax {
			return 0, fail.New(httpStatusBadRequest, "port_out_of_range", "Le port est hors de la plage autorisée.")
		}
		if _, ok := used[port]; ok {
			return 0, fail.New(httpStatusConflict, "port_in_use", fmt.Sprintf("Le port %d est déjà attribué à un autre projet.", port))
		}
		if !proc.PortFree(port) {
			return 0, fail.New(httpStatusConflict, "port_in_use", fmt.Sprintf("Le port %d est déjà utilisé.", port))
		}
		return port, nil
	}
	for port := a.cfg.PortMin; port <= a.cfg.PortMax; port++ {
		if _, ok := used[port]; ok {
			continue
		}
		if !proc.PortFree(port) {
			continue
		}
		return port, nil
	}
	return 0, fail.New(httpStatusConflict, "no_port", fmt.Sprintf("Aucun port libre entre %d et %d.", a.cfg.PortMin, a.cfg.PortMax))
}

func cleanDir(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fail.New(httpStatusBadRequest, "dir_required", "Le dossier du projet est requis.")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fail.New(httpStatusBadRequest, "dir_invalid", "Dossier invalide.")
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return "", fail.New(httpStatusBadRequest, "dir_missing", "Le dossier du projet est introuvable.")
	}
	return abs, nil
}

func checkID(id string) error {
	if len(id) < 4 || len(id) > 40 {
		return store.ErrNotFound
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
		default:
			return store.ErrNotFound
		}
	}
	return nil
}

func validateSnapshot(path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var name string
	if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='projects'`).Scan(&name); err != nil {
		return err
	}
	var check string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return fmt.Errorf("integrity %s", check)
	}
	return nil
}

type removeOnClose struct {
	*os.File
	path string
}

func (r *removeOnClose) Close() error {
	err := r.File.Close()
	_ = os.Remove(r.path)
	return err
}

const (
	httpStatusBadRequest = 400
	httpStatusNotFound   = 404
	httpStatusForbidden  = 403
	httpStatusConflict   = 409
	httpStatusInternal   = 500
)

// Interface check.
var _ api.Service = (*App)(nil)
var _ module.Host = (*App)(nil)
