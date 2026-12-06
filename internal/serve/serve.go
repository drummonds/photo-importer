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
	"time"

	"git.bytestone.uk/hum3/lofigui"

	"git.bytestone.uk/hum3/photo-importer/internal/archive"
	"git.bytestone.uk/hum3/photo-importer/internal/capture"
	"git.bytestone.uk/hum3/photo-importer/internal/dedupe"
	"git.bytestone.uk/hum3/photo-importer/internal/favicon"
	"git.bytestone.uk/hum3/photo-importer/internal/photoinbox"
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

	// Inbox is the PhotoInbox the cleanup page tidies; nil until the NAS is
	// configured.
	Inbox *photoinbox.Inbox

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

	mu    sync.Mutex
	sizes [2]folderSize // PhotoLibrary, PhotoInbox
	run   *run          // the run in progress, or nil

	listed        *photoinbox.Plan // the cleanup the page last listed, until it is used
	cleanupMsg    string           // one-shot result of the last cleanup
	cleanupFailed bool
	last          string // outcome of the most recent finished run
	failed        bool   // whether that outcome was a failure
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
	mux.HandleFunc("GET /cleanup", s.cleanupPage)
	mux.HandleFunc("GET /times", s.timesPage)
	mux.HandleFunc("POST /cleanup", s.cleanup)
	favicon.Register(mux)
	mux.HandleFunc("GET /assets/bulma.min.css", lofigui.ServeBulma)
	return mux
}

// Wait blocks until no archive run or size measurement is under way.
func (s *Server) Wait() { s.bg.Wait() }

type storeRow struct {
	Name, Path, PendingSize, Err string
	Media, Archived, Pending     int
	Filtered, Files, NotMedia    int
	Verified, Unverified         int
	CanVerify                    bool // unverified lines and an index to check them against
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
		row.Filtered, row.Files, row.NotMedia = status.Filtered, status.Files, status.NotMedia
		row.Verified, row.Unverified = status.Verified, status.Archived-status.Verified
		row.CanVerify = row.Unverified > 0 && s.cfg.Archiver != nil && s.cfg.Archiver.IndexCommand != ""
		row.PendingSize = dedupe.HumanSize(status.PendingBytes)
		rows = append(rows, row)
	}

	ctx := s.ctrl.StateDict(r)
	ctx["view"] = "archive"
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
		if res.Verified > 0 {
			msg += fmt.Sprintf("; verified %d file(s) in the library", res.Verified)
		}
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

// timesPage tabulates a store's media files by camera, with the range of
// their capture times, so that cameras with wrong clocks stand out.
func (s *Server) timesPage(w http.ResponseWriter, r *http.Request) {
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
	ctx := s.ctrl.StateDict(r)
	ctx["view"] = "times"
	ctx["store"] = store
	files, err := archive.Media(*store)
	if err != nil {
		ctx["list_err"] = err.Error()
	}
	infos := make([]capture.Info, 0, len(files))
	unread := 0
	for _, f := range files {
		info, err := capture.Read(filepath.Join(store.Path, filepath.FromSlash(f.Rel)))
		if err != nil {
			unread++
			continue
		}
		infos = append(infos, info)
	}
	ctx["rows"], ctx["files"], ctx["unread"] = capture.Table(infos, time.Now()), len(infos), unread
	if err := s.ctrl.RenderTemplate(w, ctx); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// cleanupPage lists the PhotoInbox's junk-only folders and remembers the
// listing, so that a request to remove them removes exactly what was shown.
func (s *Server) cleanupPage(w http.ResponseWriter, r *http.Request) {
	ctx := s.ctrl.StateDict(r)
	ctx["view"] = "cleanup"
	ctx["configured"] = s.cfg.Inbox != nil
	var listed *photoinbox.Plan
	if s.cfg.Inbox != nil {
		ctx["inbox"] = s.cfg.Inbox.String()
		plan, err := s.cfg.Inbox.Plan(r.Context())
		switch {
		case err != nil:
			ctx["list_err"] = err.Error()
		case len(plan.Folders) > 0:
			listed = &plan
			ctx["plan"] = plan
			ctx["plan_size"] = dedupe.HumanSize(plan.Bytes)
		}
	}
	s.mu.Lock()
	s.listed = listed
	ctx["running"] = s.run != nil
	ctx["last"], ctx["failed"] = s.cleanupMsg, s.cleanupFailed
	s.cleanupMsg, s.cleanupFailed = "", false
	s.mu.Unlock()
	if err := s.ctrl.RenderTemplate(w, ctx); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// cleanup removes what the cleanup page last listed.
func (s *Server) cleanup(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Inbox == nil {
		http.Error(w, "the PhotoInbox is not configured", http.StatusConflict)
		return
	}
	s.mu.Lock()
	if s.run != nil {
		s.mu.Unlock()
		http.Error(w, "an archive is running", http.StatusConflict)
		return
	}
	plan := s.listed
	s.listed = nil
	s.mu.Unlock()

	if plan != nil {
		err := s.cfg.Inbox.Apply(r.Context(), *plan)
		s.mu.Lock()
		if err != nil {
			s.cleanupMsg, s.cleanupFailed = "Cleanup failed: "+err.Error(), true
		} else {
			s.cleanupMsg = fmt.Sprintf("Removed %d folder(s) and %d junk file(s).", len(plan.Folders), len(plan.JunkFiles))
		}
		s.mu.Unlock()
		s.measure()
	}
	http.Redirect(w, r, "/cleanup", http.StatusSeeOther)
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
    <div class="navbar-menu is-active"><div class="navbar-start">
      <a class="navbar-item{{if ne .view "cleanup"}} is-active{{end}}" href="/">Archive</a>
      <a class="navbar-item{{if eq .view "cleanup"}} is-active{{end}}" href="/cleanup">PhotoInbox cleanup</a>
    </div></div>
  </nav>
  <section class="section pt-4">
    <div class="container">
      {{if eq .view "times"}}
      <h2 class="title is-5">Capture times: {{.store.Name}}</h2>
      <p class="mb-3"><code>{{.store.Path}}</code> — {{.files}} media file(s) by camera, most files first.
        Times are as each camera wrote them; a video's time is UTC.
        {{if .unread}}{{.unread}} file(s) could not be opened.{{end}}</p>
      {{if .list_err}}<div class="notification is-danger is-light">{{.list_err}}</div>{{end}}
      <table class="table is-narrow is-striped">
        <thead><tr><th>Camera</th><th class="has-text-right">Files</th><th>First</th><th>Last</th><th>UTC offset</th><th>Flags</th></tr></thead>
        {{range .rows}}
        <tr data-camera="{{.Camera}}" data-files="{{.Files}}">
          <td>{{.Camera}}</td><td class="has-text-right">{{.Files}}</td>
          <td>{{if not .First.IsZero}}{{.First.Format "2006-01-02 15:04:05"}}{{end}}</td>
          <td>{{if not .Last.IsZero}}{{.Last.Format "2006-01-02 15:04:05"}}{{end}}</td>
          <td>{{.Offsets}}</td>
          <td>{{range .Flags}}<span class="tag is-warning is-light mr-1">{{.}}</span>{{end}}</td>
        </tr>
        {{end}}
      </table>
      <p><a href="/">Back to the stores</a></p>
      {{else if eq .view "cleanup"}}
      {{if .last}}<div class="notification {{if .failed}}is-danger{{else}}is-success{{end}} is-light">{{.last}}</div>{{end}}
      <h2 class="title is-5">PhotoInbox cleanup</h2>
      {{if not .configured}}
      <div class="notification is-warning is-light">
        Set <code>nas.ssh</code> and <code>nas.photo_inbox</code> in the config file, then restart.
      </div>
      {{else if .list_err}}
      <div class="notification is-danger is-light">{{.list_err}}</div>
      {{else if .plan}}
      <p class="block"><code>{{.inbox}}</code> holds {{len .plan.Folders}} junk-only folder(s) in the
        {{len .plan.Top}} tree(s) below, with {{len .plan.JunkFiles}} junk file(s), {{.plan_size}}.
        A junk-only folder has nothing beneath it but thumbnail caches
        (<code>Thumbs.db</code>, <code>ZbThumbnail.info</code>, <code>*.ini</code>, <code>*.dxo</code>,
        <code>*.ptn</code>, <code>@eaDir</code>).</p>
      {{if .running}}
      <div class="notification is-info is-light">An archive is running; cleanup is off until it ends.</div>
      {{else}}
      <form method="post" action="/cleanup" class="block">
        <button class="button is-danger">Remove these {{len .plan.Folders}} folder(s)</button>
        <span class="ml-3">Removal is permanent: it does not go through the NAS recycle bin.</span>
      </form>
      {{end}}
      <div class="content"><ul>{{range .plan.Top}}<li><code>{{.}}</code></li>{{end}}</ul></div>
      {{else}}
      <p class="block"><code>{{.inbox}}</code> has no junk-only folders.</p>
      {{end}}
      {{else}}
      {{if .running}}
      <div class="notification is-info is-light">
        <form method="post" action="/cancel" class="is-pulled-right"><button class="button is-small">Cancel</button></form>
        <strong>Archiving {{.run_store}}</strong>:
        {{.progress.Archived}} of {{.progress.Total}} file(s) archived{{if .progress.Verified}}, {{.progress.Verified}} earlier one(s) verified{{end}}{{if .progress.Already}}, {{.progress.Already}} already in the library{{end}}{{if .progress.Left}}, {{.progress.Left}} left in staging{{end}}.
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
      {{range .stores}}
      <div class="box" data-store="{{.Name}}" data-files="{{.Files}}" data-notmedia="{{.NotMedia}}" data-filtered="{{.Filtered}}" data-media="{{.Media}}" data-archived="{{.Archived}}" data-verified="{{.Verified}}" data-unverified="{{.Unverified}}" data-pending="{{.Pending}}">
        <div class="level mb-2">
          <div class="level-left"><div><strong class="is-size-5">{{.Name}}</strong> <code>{{.Path}}</code>
            {{if .Err}}<br><span class="has-text-danger">{{.Err}}</span>{{end}}</div></div>
          <div class="level-right"><a class="button is-light mr-2" href="/times?store={{.Name}}">Capture times</a>{{if and $.configured (not $.running) .Pending}}
            <form method="post" action="/archive"><input type="hidden" name="store" value="{{.Name}}">
              <button class="button is-link">Archive {{.Pending}} file(s)</button></form>{{else if and $.configured (not $.running) .CanVerify}}
            <form method="post" action="/archive"><input type="hidden" name="store" value="{{.Name}}">
              <button class="button is-link is-light">Verify {{.Unverified}} file(s)</button></form>{{end}}</div>
        </div>
        <table class="table is-narrow mb-0">
          <tr><td></td><th>Files in the store</th><td class="has-text-right">{{.Files}}</td><td class="has-text-grey">every file beneath the folder</td></tr>
          <tr><td>−</td><td>Not photos or videos</td><td class="has-text-right">{{.NotMedia}}</td><td class="has-text-grey">other file types, dotfiles and dot folders; never archived</td></tr>
          <tr><td>−</td><td>Filtered by exclude patterns</td><td class="has-text-right">{{.Filtered}}</td><td class="has-text-grey">photos and videos the store's <code>exclude</code> list matches; never archived</td></tr>
          <tr><td>=</td><th>Media for the PhotoLibrary</th><th class="has-text-right">{{.Media}}</th><td class="has-text-grey">what should end up in the library</td></tr>
          <tr><td></td><td class="pl-5">Archived</td><td class="has-text-right">{{.Archived}}</td><td class="has-text-grey">recorded in the archive record</td></tr>
          <tr><td></td><td class="pl-6">Verified in the library</td><td class="has-text-right">{{.Verified}}</td><td class="has-text-grey">the file's SHA-1 is in PhotoPrism's index; the record holds its library path</td></tr>
          <tr><td></td><td class="pl-6">Not verified</td><td class="has-text-right">{{.Unverified}}</td><td class="has-text-grey">{{if .Unverified}}a run saw PhotoPrism take the file from staging, but it has not been found in the index{{else}}none{{end}}</td></tr>
          <tr><td></td><td class="pl-5">To archive</td><td class="has-text-right">{{.Pending}}</td><td class="has-text-grey">{{if .Pending}}{{.PendingSize}} not yet sent{{else}}nothing left to send{{end}}</td></tr>
        </table>
      </div>
      {{end}}
      {{end}}
    </div>
  </section>
</body>
</html>`
