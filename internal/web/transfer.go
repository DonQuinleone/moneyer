package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"moneyer/internal/auth"
	"moneyer/internal/fields"
	"moneyer/internal/store"
	"moneyer/internal/transfer"
)

type job struct {
	ID, UserID, CollectionID, Path, File string
	Kind                                 string
	Coins, Sets, Photos                  int
	Problems                             []string
	Suggested                            []transfer.Suggestion
	Started                              time.Time

	mu          sync.Mutex
	state       string // "ready", "running", "done" or "failed"
	done, total int
	result      transfer.Result
	err         string
}

// status is a copy of what changes while a job runs.
type status struct {
	State  string          `json:"state"`
	Done   int             `json:"done"`
	Total  int             `json:"total"`
	Error  string          `json:"error,omitempty"`
	Result transfer.Result `json:"-"`
}

func (j *job) status() status {
	j.mu.Lock()
	defer j.mu.Unlock()
	return status{j.state, j.done, j.total, j.err, j.result}
}

type jobs struct {
	mu   sync.Mutex
	list map[string]*job
	// sending is who is uploading a file now.
	sending map[string]bool
}

// claim lets each person have one import at a time. It forgets files they looked into and left.
func (l *jobs) claim(user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sending[user] {
		return false
	}
	for id, j := range l.list {
		if j.UserID != user {
			continue
		}
		switch j.status().State {
		case "running":
			return false
		case "ready":
			os.Remove(j.Path)
			delete(l.list, id)
		}
	}
	if l.sending == nil {
		l.sending = map[string]bool{}
	}
	l.sending[user] = true
	return true
}

func (l *jobs) release(user string) { l.mu.Lock(); defer l.mu.Unlock(); delete(l.sending, user) }

func (l *jobs) add(j *job) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.list == nil {
		l.list = map[string]*job{}
	}
	for id, old := range l.list {
		if time.Since(old.Started) > 48*time.Hour {
			delete(l.list, id)
		}
	}
	l.list[j.ID] = j
}

func (l *jobs) get(id string) *job { l.mu.Lock(); defer l.mu.Unlock(); return l.list[id] }

func (s *Server) transfer(q *req) error {
	return s.render(q, "transfer", "Import and export", map[string]any{"Largest": s.cfg.Int("limits.import_mb")})
}

func (s *Server) upload(q *req) error {
	if !s.jobs.claim(q.user.ID) {
		return say("one import at a time: wait until the last one has finished")
	}
	defer s.jobs.release(q.user.ID)
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, int64(s.cfg.Int("limits.import_mb"))<<20)
	parts, err := q.r.MultipartReader()
	if err != nil {
		return say("choose a file first")
	}
	for {
		p, err := parts.NextPart()
		if err == io.EOF {
			return say("choose a file first")
		}
		if err != nil {
			return err
		}
		if p.FormName() != "file" || p.FileName() == "" {
			continue
		}
		dir := filepath.Join(s.cfg.Data, "imports")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		j := &job{ID: auth.NewCode(), UserID: q.user.ID, CollectionID: q.view.CollectionID, File: p.FileName(), Started: time.Now(), state: "ready"}
		j.Path = filepath.Join(dir, j.ID)
		f, err := os.OpenFile(j.Path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, p)
		if err2 := f.Close(); err == nil {
			err = err2
		}
		if err != nil {
			os.Remove(j.Path)
			return err
		}
		src, err := transfer.Open(j.Path)
		if err != nil {
			os.Remove(j.Path)
			return problem{err}
		}
		defer src.Close()
		j.Kind, j.Coins, j.Sets, j.Photos, j.Problems, j.Suggested = src.Kind, src.Count(), len(src.Sets), src.Photos(), src.Problems, src.Suggest()
		s.jobs.add(j)
		return q.redirect(q.home() + "/import/" + j.ID)
	}
}

func (s *Server) importJob(q *req) error {
	j := s.jobs.get(q.path("job"))
	if j == nil || j.UserID != q.user.ID || j.CollectionID != q.view.CollectionID {
		return store.ErrNotFound
	}
	if q.r.Method == "POST" {
		q.r.ParseForm()
		if q.form("action") == "cancel" {
			if j.status().State == "ready" {
				os.Remove(j.Path)
			}
			return q.redirect(q.home() + "/transfer")
		}
		var group []transfer.Suggestion
		for i, g := range j.Suggested {
			if slices.Contains(q.r.PostForm["group"], fmt.Sprint(i)) {
				group = append(group, g)
			}
		}
		j.mu.Lock()
		start := j.state == "ready"
		if start {
			j.state, j.total = "running", j.Coins
		}
		j.mu.Unlock()
		if start {
			go s.runImport(context.WithoutCancel(q.ctx()), j, q.view, group)
		}
		return q.redirect(q.r.URL.Path)
	}
	if strings.Contains(q.r.Header.Get("Accept"), "application/json") {
		writeJSON(q.w, 200, j.status())
		return nil
	}
	return s.render(q, "import", "Import", map[string]any{"Job": j, "Status": j.status()})
}

func (s *Server) runImport(ctx context.Context, j *job, v store.Viewer, group []transfer.Suggestion) {
	finish := func(state string, r transfer.Result, err error) {
		j.mu.Lock()
		defer j.mu.Unlock()
		j.state, j.result = state, r
		if err != nil {
			j.err = sentence(err)
		}
	}
	defer os.Remove(j.Path)
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("import", "panic", p)
			finish("failed", transfer.Result{}, fmt.Errorf("the file could not be read"))
		}
	}()
	src, err := transfer.Open(j.Path)
	if err != nil {
		finish("failed", transfer.Result{}, err)
		return
	}
	defer src.Close()
	res, err := transfer.Run(ctx, s.db, s.photos, v, src, group, func(done, total int) {
		j.mu.Lock()
		j.done, j.total = done, total
		j.mu.Unlock()
	})
	if err != nil {
		s.log.Error("import", "error", err)
		finish("failed", res, err)
		return
	}
	finish("done", res, nil)
}

func (s *Server) export(q *req) error {
	query := q.query()
	coins, err := s.db.Coins(q.ctx(), q.view, query.Filter, store.Order{Key: "created"})
	if err != nil {
		return err
	}
	kind := q.path("kind")
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`"\/:*?<>|`, r) || r < 32 || r > 126 {
			return '-'
		}
		return r
	}, q.view.Collection) + " " + time.Now().Format(time.DateOnly)
	attach := func(mime, ext string) {
		q.w.Header().Set("Content-Type", mime)
		q.w.Header().Set("Content-Disposition", `attachment; filename="`+name+ext+`"`)
	}
	if kind == "csv" {
		var list []fields.Field
		for _, f := range fields.All {
			if q.view.Sees(f) {
				list = append(list, f)
			}
		}
		attach("text/csv; charset=utf-8", ".csv")
		// Excel reads the file as UTF-8 only with this mark in front.
		io.WriteString(q.w, "\ufeff")
		return transfer.WriteCSV(q.w, coins, list, q.view.Private)
	}
	sets, err := s.db.Sets(q.ctx(), q.view)
	if err != nil {
		return err
	}
	if query.Filter.Active() {
		sets = slices.DeleteFunc(sets, func(x store.Set) bool {
			return !slices.ContainsFunc(coins, func(c store.Coin) bool { return c.SetID == x.ID })
		})
	}
	// Written to a file first, so that a failure is not half a download.
	dir, err := os.MkdirTemp("", "moneyer-export-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "export")
	switch kind {
	case "backup":
		var prefs []byte
		if q.view.Owner {
			if prefs, err = q.prefs.Export(); err != nil {
				return err
			}
		}
		f, err := os.Create(path)
		if err != nil {
			return err
		}
		err = transfer.WriteBackup(f, q.view.Collection, coins, sets, s.photos, prefs)
		if err2 := f.Close(); err == nil {
			err = err2
		}
		if err != nil {
			return err
		}
		attach("application/zip", ".zip")
	case "opennumismat":
		if err := transfer.WriteOpenNumismat(path, coins, sets, s.photos); err != nil {
			return err
		}
		attach("application/vnd.sqlite3", ".db")
	default:
		return store.ErrNotFound
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(q.w, f)
	return err
}
