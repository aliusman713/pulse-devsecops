// dora-exporter turns two kinds of webhook events into Prometheus metrics
// that back the Grafana DORA dashboard:
//   POST /deploy-event    <- called by CI (ci.yaml) on every successful deploy
//   POST /rollback-event  <- called by Alertmanager when a canary is aborted
//
// It is intentionally small: a real production setup would pull deploy
// history from ArgoCD's API and rollback events from the Argo Rollouts
// controller directly, but a push-based exporter is enough to make all
// four DORA metrics real and demoable within a 7-day hackathon.
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	deployEvents = promauto.NewCounter(prometheus.CounterOpts{
		Name: "pulse_deploy_events_total",
		Help: "Total number of completed deploys (drives deployment frequency)",
	})
	leadTime = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "pulse_lead_time_seconds",
		Help: "Most recent lead time: commit push to deploy-recorded, in seconds",
	})
	rollbackDuration = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "pulse_rollback_duration_seconds",
		Help: "Most recent MTTR: time from rollback-start to rollback-complete, in seconds",
	})

	mu            sync.Mutex
	rollbackStart time.Time
)

type deployEvent struct {
	Service     string `json:"service"`
	SHA         string `json:"sha"`
	Timestamp   string `json:"timestamp"`
	CommitTime  string `json:"commit_time,omitempty"` // optional: pass from CI for real lead time
}

type rollbackEvent struct {
	Phase string `json:"phase"` // "start" or "complete"
}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/deploy-event", handleDeployEvent)
	mux.HandleFunc("/rollback-event", handleRollbackEvent)

	log.Println("dora-exporter listening on :8090")
	log.Fatal(http.ListenAndServe(":8090", mux))
}

func handleDeployEvent(w http.ResponseWriter, r *http.Request) {
	var e deployEvent
	if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
		http.Error(w, "bad payload", http.StatusBadRequest)
		return
	}
	deployEvents.Inc()

	if e.CommitTime != "" {
		if ct, err := time.Parse(time.RFC3339, e.CommitTime); err == nil {
			if dt, err2 := time.Parse(time.RFC3339, e.Timestamp); err2 == nil {
				leadTime.Set(dt.Sub(ct).Seconds())
			}
		}
	}
	w.WriteHeader(http.StatusAccepted)
}

func handleRollbackEvent(w http.ResponseWriter, r *http.Request) {
	var e rollbackEvent
	if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
		http.Error(w, "bad payload", http.StatusBadRequest)
		return
	}

	mu.Lock()
	defer mu.Unlock()
	switch e.Phase {
	case "start":
		rollbackStart = time.Now()
	case "complete":
		if !rollbackStart.IsZero() {
			rollbackDuration.Set(time.Since(rollbackStart).Seconds())
			rollbackStart = time.Time{}
		}
	}
	w.WriteHeader(http.StatusAccepted)
}
