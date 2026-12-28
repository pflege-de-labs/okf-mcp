// Package health provides liveness and readiness HTTP handlers for the
// server's http transport mode.
package health

import (
	"net/http"
	"sync/atomic"
)

// Ready gates the readiness handler. It starts false and should be set to
// true once startup work (e.g. loading catalogs) has completed.
type Ready struct {
	ready atomic.Bool
}

// SetReady marks the server as ready to serve traffic.
func (r *Ready) SetReady() {
	r.ready.Store(true)
}

// LivezHandler always reports healthy once the process is running.
func LivezHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
}

// ReadyzHandler reports healthy once r.SetReady has been called.
func (r *Ready) ReadyzHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !r.ready.Load() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
}
