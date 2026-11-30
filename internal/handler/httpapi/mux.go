// Package httpapi is the driving HTTP adapter: routing and request parsing.
// It depends only on dto contracts, never on domain or adapter packages.
package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/guilherme-grimm/agent-otel/internal/buildinfo"
)

// NewMux returns the sidecar's HTTP router.
func NewMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health)
	return mux
}

type healthResponse struct {
	Status  string `json:"status"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

func health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	// Encoding a fixed struct to a ResponseWriter can only fail on a broken
	// connection, which there is nothing useful to do about.
	_ = json.NewEncoder(w).Encode(healthResponse{
		Status:  "ok",
		Name:    buildinfo.Name,
		Version: buildinfo.Version,
	})
}
