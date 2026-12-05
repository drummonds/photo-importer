// Package serve is the local web page that manages archiving: it shows where
// the PhotoLibrary is, how much of each store is not yet archived, and runs
// one archive at a time on request.
package serve

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"git.bytestone.uk/hum3/lofigui"

	"git.bytestone.uk/hum3/photo-importer/internal/archive"
	"git.bytestone.uk/hum3/photo-importer/internal/dedupe"
	"git.bytestone.uk/hum3/photo-importer/internal/favicon"
)

// Config is what the page manages.
type Config struct {
	Stores []archive.Store
	Record *archive.Record

	// Library describes where the PhotoLibrary is, for display.
	Library string

	// Archiver is nil until the NAS is configured; the page then explains
	// what to set and offers no archiving.
	Archiver *archive.Archiver
}

// Server serves the page.
type Server struct {
	cfg  Config
	ctrl *lofigui.Controller

	mu     sync.Mutex
	run    *run   // the run in progress, or nil
	last   string // outcome of the most recent finished run
	failed bool   // whether that outcome was a failure
}

// run is one archive in progress.
type run struct {
	store    string
	progress archive.Progress
	cancel   context.CancelFunc
	done     chan struct{}
}

// New checks the stores and returns a server for them.
func New(cfg Config) (*Server, error) {
	seen := map[string]bool{}
	for _, s := range cfg.Stores {
		if s.Name == "" || !filepath.IsLocal(s.Name) || strings.ContainsAny(s.Name, `/\`) {
			return nil, fmt.Errorf("store name %q: want a plain name without slashes", s.Name)
		}
		if seen[s.Name] {
			return nil, fmt.Errorf("store name %q is used twice", s.Name)
		}
		seen[s.Name] = true
	}
	ctrl, err := lofigui.NewController(lofigui.ControllerConfig{TemplateString: pageTemplate, Name: "photo-importer"})
	if err != nil {
		return nil, err
	}
	return &Server{cfg: cfg, ctrl: ctrl}, nil
}

// Handler routes the page.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("POST /archive", s.archive)
	mux.HandleFunc("POST /cancel", s.cancel)
	favicon.Register(mux)
	mux.HandleFunc("GET /assets/bulma.min.css", lofigui.ServeBulma)
	return mux
}

// Wait blocks until no run is in progress.
func (s *Server) Wait() {
	s.mu.Lock()
	r := s.run
	s.mu.Unlock()
	if r != nil {
		<-r.done
	}
}

type storeRow struct {
	Name, Path, PendingSize, Err string
	Media, Archived, Pending     int
}

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	var rows []storeRow
	for _, st := range s.cfg.Stores {
		row := storeRow{Name: st.Name, Path: st.Path}
		status, err := archive.Scan(st, s.cfg.Record)
		if err != nil {
			row.Err = err.Error()
		}
		row.Media, row.Archived, row.Pending = status.Media, status.Archived, len(status.Pending)
		row.PendingSize = dedupe.HumanSize(status.PendingBytes)
		rows = append(rows, row)
	}

	ctx := s.ctrl.StateDict(r)
	ctx["stores"] = rows
	ctx["library"] = s.cfg.Library
	ctx["configured"] = s.cfg.Archiver != nil
	if s.cfg.Archiver != nil {
		ctx["inbox"] = s.cfg.Archiver.Inbox.String()
	}
	s.mu.Lock()
	ctx["running"] = s.run != nil
	if s.run != nil {
		ctx["run_store"], ctx["progress"] = s.run.store, s.run.progress
	}
	ctx["last"], ctx["failed"] = s.last, s.failed
	s.mu.Unlock()

	if err := s.ctrl.RenderTemplate(w, ctx); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) archive(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Archiver == nil {
		http.Error(w, "the NAS is not configured", http.StatusConflict)
		return
	}
	var store *archive.Store
	for i := range s.cfg.Stores {
		if s.cfg.Stores[i].Name == r.FormValue("store") {
			store = &s.cfg.Stores[i]
		}
	}
	if store == nil {
		http.Error(w, "no such store", http.StatusNotFound)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	job := &run{store: store.Name, cancel: cancel, done: make(chan struct{})}
	s.mu.Lock()
	if s.run != nil {
		s.mu.Unlock()
		cancel()
		http.Error(w, "an archive is already running", http.StatusConflict)
		return
	}
	s.run, s.last, s.failed = job, "", false
	s.mu.Unlock()

	go func() {
		res, err := s.cfg.Archiver.Run(ctx, *store, func(p archive.Progress) {
			s.mu.Lock()
			job.progress = p
			s.mu.Unlock()
		})
		msg := fmt.Sprintf("%s: archived %d file(s)", store.Name, res.Archived)
		if n := len(res.Left); n > 0 {
			msg += fmt.Sprintf("; %d left in staging (the import did not take them)", n)
		}
		switch {
		case ctx.Err() != nil:
			msg += "; cancelled"
		case err != nil:
			msg += "; stopped: " + err.Error()
		}
		cancel()
		s.mu.Lock()
		s.run, s.last, s.failed = nil, msg, err != nil
		s.mu.Unlock()
		close(job.done)
	}()
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.run != nil {
		s.run.cancel()
	}
	s.mu.Unlock()
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

const pageTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  {{if .running}}<meta http-equiv="refresh" content="3">{{end}}
  <title>photo-importer</title>
  <link rel="stylesheet" href="/assets/bulma.min.css">
  ` + favicon.Link + `
</head>
<body>
  <nav class="navbar is-light" role="navigation" aria-label="main navigation">
    <div class="navbar-brand"><a class="navbar-item has-text-weight-bold" href="/">photo-importer</a></div>
  </nav>
  <section class="section pt-4">
    <div class="container">
      {{if .running}}
      <div class="notification is-info is-light">
        <form method="post" action="/cancel" class="is-pulled-right"><button class="button is-small">Cancel</button></form>
        <strong>Archiving {{.run_store}}</strong>:
        {{.progress.Archived}} of {{.progress.Total}} file(s) archived{{if .progress.Left}}, {{.progress.Left}} left in staging{{end}}.
        <progress class="progress is-info mt-2" value="{{.progress.Archived}}" max="{{.progress.Total}}"></progress>
      </div>
      {{else if .last}}
      <div class="notification {{if .failed}}is-danger{{else}}is-success{{end}} is-light">{{.last}}</div>
      {{end}}

      <h2 class="title is-5">Archive</h2>
      <table class="table is-narrow">
        <tr><th>PhotoLibrary</th><td><code>{{.library}}</code></td><td>the originals PhotoPrism indexes</td></tr>
        <tr><th>PhotoInbox</th><td>{{if .configured}}<code>{{.inbox}}</code>{{else}}not configured{{end}}</td><td>where files are staged for PhotoPrism to import</td></tr>
      </table>
      {{if not .configured}}
      <div class="notification is-warning is-light">
        Archiving is off. Set <code>nas.ssh</code>, <code>nas.photo_inbox</code> and
        <code>nas.import_command</code> in the config file, then restart.
      </div>
      {{end}}

      <h2 class="title is-5">Stores</h2>
      <table class="table is-fullwidth is-striped">
        <thead><tr><th>Store</th><th>Path</th><th class="has-text-right">Media</th><th class="has-text-right">Archived</th><th class="has-text-right">To archive</th><th></th></tr></thead>
        <tbody>
        {{range .stores}}
        <tr data-store="{{.Name}}" data-media="{{.Media}}" data-archived="{{.Archived}}" data-pending="{{.Pending}}">
          <td><strong>{{.Name}}</strong></td>
          <td><code>{{.Path}}</code>{{if .Err}}<br><span class="has-text-danger">{{.Err}}</span>{{end}}</td>
          <td class="has-text-right">{{.Media}}</td>
          <td class="has-text-right">{{.Archived}}</td>
          <td class="has-text-right">{{.Pending}}{{if .Pending}} ({{.PendingSize}}){{end}}</td>
          <td>{{if and $.configured (not $.running) .Pending}}
            <form method="post" action="/archive"><input type="hidden" name="store" value="{{.Name}}">
              <button class="button is-small is-link">Archive</button></form>{{end}}</td>
        </tr>
        {{end}}
        </tbody>
      </table>
    </div>
  </section>
</body>
</html>`
