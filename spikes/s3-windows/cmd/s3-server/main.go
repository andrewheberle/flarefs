// Command s3-server holds one Volume in memory and serves it to spike
// clients over HTTP + JSON. It runs on any OS; run it on the host so the
// test VMs can be snapshotted and reset without losing the Volume.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/andrewheberle/flarefs/spikes/s3-windows/api"
	"github.com/andrewheberle/flarefs/spikes/s3-windows/volume"
)

func main() {
	listen := flag.String("listen", ":8080", "address to listen on")
	preload := flag.String("preload", "", "folder to load into the Volume at start-up")
	label := flag.String("label", "FlareFS", "Volume label shown by Windows")
	verbose := flag.Bool("v", false, "log every request")
	flag.Parse()

	vol := volume.New(*label)
	if *preload != "" {
		files, folders, err := vol.Preload(*preload)
		if err != nil {
			log.Fatalf("preload: %v", err)
		}
		log.Printf("preloaded %d files and %d folders from %s", files, folders, *preload)
	}

	s := &server{vol: vol}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/volume", s.volumeInfo)
	mux.HandleFunc("POST /v1/sessions", s.registerSession)
	mux.HandleFunc("DELETE /v1/sessions/{name}", s.dropSession)
	mux.HandleFunc("GET /v1/stat", s.stat)
	mux.HandleFunc("POST /v1/open", s.open)
	mux.HandleFunc("DELETE /v1/handles/{id}", s.release)
	mux.HandleFunc("POST /v1/delete-mark", s.markDelete)
	mux.HandleFunc("DELETE /v1/delete-mark", s.unmark)
	mux.HandleFunc("GET /v1/list", s.list)
	mux.HandleFunc("GET /v1/content", s.content)
	mux.HandleFunc("PUT /v1/content", s.commit)
	mux.HandleFunc("POST /v1/create", s.create)
	mux.HandleFunc("PATCH /v1/meta", s.setMeta)
	mux.HandleFunc("POST /v1/rename", s.rename)
	mux.HandleFunc("DELETE /v1/entry", s.deleteEntry)

	var handler http.Handler = mux
	if *verbose {
		handler = logRequests(mux)
	}
	log.Printf("serving Volume %q on %s", *label, *listen)
	log.Fatal(http.ListenAndServe(*listen, handler))
}

type server struct {
	vol *volume.Volume
}

func (s *server) volumeInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.vol.Info())
}

func (s *server) registerSession(w http.ResponseWriter, r *http.Request) {
	var sess api.Session
	if err := json.NewDecoder(r.Body).Decode(&sess); err != nil || sess.Name == "" {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "body must be {\"name\": \"...\"}")
		return
	}
	if replaced, dropped := s.vol.RegisterSession(sess.Name); replaced || dropped > 0 {
		log.Printf("session %q re-registered (replaced the previous one, dropped %d handles)", sess.Name, dropped)
	} else {
		log.Printf("session %q registered", sess.Name)
	}
	writeJSON(w, sess)
}

func (s *server) dropSession(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if existed, dropped := s.vol.DropSession(name); existed || dropped > 0 {
		log.Printf("session %q dropped with %d handles", name, dropped)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) stat(w http.ResponseWriter, r *http.Request) {
	e, err := s.vol.Stat(r.URL.Query().Get("path"))
	if err != nil {
		writeVolumeError(w, err)
		return
	}
	writeJSON(w, e)
}

func (s *server) open(w http.ResponseWriter, r *http.Request) {
	var req api.OpenRequest
	if !readJSON(w, r, &req) {
		return
	}
	o, err := s.vol.Open(session(r), req)
	if err != nil {
		writeVolumeError(w, err)
		return
	}
	writeJSON(w, o)
}

func (s *server) release(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "id must be a Handle ID")
		return
	}
	s.vol.Release(session(r), id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) markDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	if err := s.vol.MarkDelete(session(r), id); err != nil {
		writeVolumeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) unmark(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	s.vol.Unmark(session(r), id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	entries, err := s.vol.List(id)
	if err != nil {
		writeVolumeError(w, err)
		return
	}
	writeJSON(w, entries)
}

func (s *server) content(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	data, err := s.vol.Content(id)
	if err != nil {
		writeVolumeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (s *server) commit(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
		return
	}
	e, err := s.vol.Commit(id, data)
	if err != nil {
		writeVolumeError(w, err)
		return
	}
	log.Printf("commit id=%d %q %d bytes session=%q", id, e.Name, len(data), r.Header.Get(api.SessionHeader))
	writeJSON(w, e)
}

func (s *server) create(w http.ResponseWriter, r *http.Request) {
	var req api.CreateRequest
	if !readJSON(w, r, &req) {
		return
	}
	o, err := s.vol.CreateOpen(session(r), req)
	if err != nil {
		writeVolumeError(w, err)
		return
	}
	writeJSON(w, o)
}

func (s *server) setMeta(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	var req api.MetaRequest
	if !readJSON(w, r, &req) {
		return
	}
	e, err := s.vol.SetMeta(id, req)
	if err != nil {
		writeVolumeError(w, err)
		return
	}
	writeJSON(w, e)
}

func (s *server) rename(w http.ResponseWriter, r *http.Request) {
	var req api.RenameRequest
	if !readJSON(w, r, &req) {
		return
	}
	e, err := s.vol.Rename(session(r), req.From, req.To, req.Replace)
	if err != nil {
		writeVolumeError(w, err)
		return
	}
	writeJSON(w, e)
}

func (s *server) deleteEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	deferred, err := s.vol.Delete(session(r), id)
	if err != nil {
		writeVolumeError(w, err)
		return
	}
	if deferred {
		log.Printf("delete id=%d by session %q deferred until other sessions' handles close", id, session(r))
	}
	w.WriteHeader(http.StatusNoContent)
}

// session is the calling Session's name.
func session(r *http.Request) string { return r.Header.Get(api.SessionHeader) }

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
		return false
	}
	return true
}

func idParam(w http.ResponseWriter, r *http.Request) (uint64, bool) {
	id, err := strconv.ParseUint(r.URL.Query().Get("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "id must be a file ID")
		return 0, false
	}
	return id, true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(api.Error{Code: code, Message: msg})
}

func writeVolumeError(w http.ResponseWriter, err error) {
	var refusal *volume.Refusal
	if errors.As(err, &refusal) {
		log.Printf("REFUSED (%v): %s", refusal.Err, refusal.Detail)
	}
	switch {
	case errors.Is(err, volume.ErrSharingViolation):
		writeError(w, http.StatusConflict, api.CodeSharingViolation, "")
	case errors.Is(err, volume.ErrDeletePending):
		writeError(w, http.StatusConflict, api.CodeDeletePending, "")
	case errors.Is(err, volume.ErrIsADirectory):
		writeError(w, http.StatusBadRequest, api.CodeIsADirectory, "")
	case errors.Is(err, volume.ErrNameNotFound):
		writeError(w, http.StatusNotFound, api.CodeNameNotFound, "")
	case errors.Is(err, volume.ErrPathNotFound):
		writeError(w, http.StatusNotFound, api.CodePathNotFound, "")
	case errors.Is(err, volume.ErrNotADirectory):
		writeError(w, http.StatusBadRequest, api.CodeNotADirectory, "")
	case errors.Is(err, volume.ErrExists):
		writeError(w, http.StatusConflict, api.CodeNameCollision, "")
	case errors.Is(err, volume.ErrDirNotEmpty):
		writeError(w, http.StatusConflict, api.CodeDirNotEmpty, "")
	case errors.Is(err, volume.ErrAccessDenied):
		writeError(w, http.StatusForbidden, api.CodeAccessDenied, err.Error())
	case errors.Is(err, volume.ErrInvalid):
		writeError(w, http.StatusBadRequest, api.CodeInvalid, "")
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s session=%q %s", r.Method, r.URL.Path, r.URL.RawQuery,
			r.Header.Get(api.SessionHeader), time.Since(start))
	})
}
