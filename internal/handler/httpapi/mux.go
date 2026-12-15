package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/guilherme-grimm/agent-otel/internal/buildinfo"
)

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
	_ = json.NewEncoder(w).Encode(healthResponse{
		Status:  "ok",
		Name:    buildinfo.Name,
		Version: buildinfo.Version,
	})
}
