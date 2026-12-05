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

	// LibrarySize and InboxSize measure the PhotoLibrary and PhotoInbox.
	// They are slow, so the server calls them in the background. Nil means
	// the folder cannot be measured and the page shows no size for it.
	LibrarySize, InboxSize func(context.Context) (int64, error)
}

// folderSize is what the page knows of a folder's size.
type folderSize struct {
	Bytes     int64
	Known     bool   // Bytes holds a measurement
	Err       string // why the latest measurement failed
	Measuring bool
	Shown     bool // the folder can be measured at all
}

// Text is the size as the page shows it.
func (f folderSize) Text() string {
	switch {
	case f.Known:
		return dedupe.HumanSize(f.Bytes)
	case f.Measuring:
		return "measuring…"
	case f.Err != "":
		return "unknown"
	}
	return ""
}

// Server serves the page.
type Server struct {
	cfg  Config
	ctrl *lofigui.Controller

	bg        sync.WaitGroup // archive runs and size measurements under way
	measuring sync.Mutex     // one round of measurements at a time

	mu     sync.Mutex
	sizes  [2]folderSize // PhotoLibrary, PhotoInbox
	run    *run          // the run in progress, or nil
	last   string        // outcome of the most recent finished run
	failed bool          // whether that outcome was a failure
}

// run is one archive in progress.
type run struct {
	store    string
	progress archive.Progress
	cancel   context.CancelFunc
}

// New checks the stores and returns a server for them.
func New(cfg Config) (*Server, error) {
	seen := map[string]bool{}
	for _, s := range cfg.Stores {
		if s.Name == "" || !filepath.IsLocal(s.Name) || strings.ContainsAny(s.Name, `/\`) {
			return nil, fmt.Errorf("store name %q: want a plain name without slashes", s.Name)
		}
		if err := s.Validate(); err != nil {
			return nil, err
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
	s := &Server{cfg: cfg, ctrl: ctrl}
	s.measure()
	return s, nil
}

// measure starts measuring the PhotoLibrary and PhotoInbox in the
// background. A size already known stays on show until the new one arrives.
func (s *Server) measure() {
	fns := [2]func(context.Context) (int64, error){s.cfg.LibrarySize, s.cfg.InboxSize}
	s.mu.Lock()
	for i, fn := range fns {
		s.sizes[i].Shown = fn != nil
		s.sizes[i].Measuring = fn != nil
	}
	s.mu.Unlock()
	s.bg.Go(func() {
		s.measuring.Lock()
		defer s.measuring.Unlock()
		for i, fn := range fns {
			if fn == nil {
				continue
			}
			n, err := fn(context.Background())
			s.mu.Lock()
			if err != nil {
				s.sizes[i] = folderSize{Shown: true, Err: err.Error()}
			} else {
				s.sizes[i] = folderSize{Shown: true, Bytes: n, Known: true}
			}
			s.mu.Unlock()
		}
	})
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

// Wait blocks until no archive run or size measurement is under way.
func (s *Server) Wait() { s.bg.Wait() }

type storeRow struct {
	Name, Path, PendingSize, Err string
	Media, Archived, Pending     int
	Filtered                     int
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
		row.Filtered = status.Filtered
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
	ctx["library_size"], ctx["inbox_size"] = s.sizes[0], s.sizes[1]
	ctx["refresh"] = s.run != nil || s.sizes[0].Measuring || s.sizes[1].Measuring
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
	job := &run{store: store.Name, cancel: cancel}
	s.mu.Lock()
	if s.run != nil {
		s.mu.Unlock()
		cancel()
		http.Error(w, "an archive is already running", http.StatusConflict)
		return
	}
	s.run, s.last, s.failed = job, "", false
	s.mu.Unlock()

	s.bg.Go(func() {
		res, err := s.cfg.Archiver.Run(ctx, *store, func(p archive.Progress) {
			s.mu.Lock()
			job.progress = p
			s.mu.Unlock()
		})
		msg := fmt.Sprintf("%s: archived %d file(s)", store.Name, res.Archived)
		if res.Already > 0 {
			msg += fmt.Sprintf("; %d already in the library", res.Already)
		}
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
		s.measure()
	})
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

const pageTemplate = `{{define "size"}}<td class="has-text-right">{{if .Shown}}{{.Text}}{{if .Err}}<br><span class="has-text-danger">{{.Err}}</span>{{end}}{{end}}</td>{{end}}<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  {{if .refresh}}<meta http-equiv="refresh" content="3">{{end}}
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
        {{.progress.Archived}} of {{.progress.Total}} file(s) archived{{if .progress.Already}}, {{.progress.Already}} already in the library{{end}}{{if .progress.Left}}, {{.progress.Left}} left in staging{{end}}.
        <progress class="progress is-info mt-2" value="{{.progress.Done}}" max="{{.progress.Total}}"></progress>
      </div>
      {{else if .last}}
      <div class="notification {{if .failed}}is-danger{{else}}is-success{{end}} is-light">{{.last}}</div>
      {{end}}

      <h2 class="title is-5">Archive</h2>
      <table class="table is-narrow">
        <tr><th>PhotoLibrary</th><td><code>{{.library}}</code></td>{{template "size" .library_size}}<td>the originals PhotoPrism indexes</td></tr>
        <tr><th>PhotoInbox</th><td>{{if .configured}}<code>{{.inbox}}</code>{{else}}not configured{{end}}</td>{{template "size" .inbox_size}}<td>where files are staged for PhotoPrism to import</td></tr>
      </table>
      {{if not .configured}}
      <div class="notification is-warning is-light">
        Archiving is off. Set <code>nas.ssh</code>, <code>nas.photo_inbox</code> and
        <code>nas.import_command</code> in the config file, then restart.
      </div>
      {{end}}

      <h2 class="title is-5">Stores</h2>
      <table class="table is-fullwidth is-striped">
        <thead><tr><th>Store</th><th>Path</th><th class="has-text-right">Filtered</th><th class="has-text-right">Media</th><th class="has-text-right">Archived</th><th class="has-text-right">To archive</th><th></th></tr></thead>
        <tbody>
        {{range .stores}}
        <tr data-store="{{.Name}}" data-media="{{.Media}}" data-archived="{{.Archived}}" data-pending="{{.Pending}}" data-filtered="{{.Filtered}}">
          <td><strong>{{.Name}}</strong></td>
          <td><code>{{.Path}}</code>{{if .Err}}<br><span class="has-text-danger">{{.Err}}</span>{{end}}</td>
          <td class="has-text-right">{{.Filtered}}</td>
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
