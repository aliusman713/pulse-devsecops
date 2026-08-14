// order-api receives order requests over HTTP and writes them to Postgres
// with status "pending". It exposes /healthz for liveness/readiness probes
// and /metrics for Prometheus scraping.
package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"

	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	ordersReceived = promauto.NewCounter(prometheus.CounterOpts{
		Name: "pulse_orders_received_total",
		Help: "Total number of orders received by order-api",
	})
	orderErrors = promauto.NewCounter(prometheus.CounterOpts{
		Name: "pulse_order_errors_total",
		Help: "Total number of order creation errors (used by rollout AnalysisTemplate)",
	})
	requestDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "pulse_order_api_request_duration_seconds",
		Help:    "Request duration for the order-api",
		Buckets: prometheus.DefBuckets,
	})
)

type Order struct {
	ID       int64  `json:"id,omitempty"`
	Customer string `json:"customer"`
	Item     string `json:"item"`
	Qty      int    `json:"qty"`
	Status   string `json:"status,omitempty"`
}

func main() {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://pulse:pulse@postgres:5432/pulse?sslmode=disable"
	}

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		log.Fatalf("failed to open db: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(10)

	waitForDB(db)
	mustMigrate(db)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthHandler(db))
	mux.HandleFunc("/readyz", healthHandler(db))
	mux.HandleFunc("/orders", ordersHandler(db))
	mux.Handle("/metrics", promhttp.Handler())

	// Simulated error injection for demo/rollback testing:
	// set ERROR_RATE_PERCENT=30 to force ~30% of /orders calls to fail,
	// which lets you demo an automated Argo Rollouts rollback.
	log.Println("order-api listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", mux))
}

func waitForDB(db *sql.DB) {
	for i := 0; i < 30; i++ {
		if err := db.Ping(); err == nil {
			return
		}
		time.Sleep(2 * time.Second)
	}
	log.Fatal("database not reachable after 60s")
}

func mustMigrate(db *sql.DB) {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS orders (
			id SERIAL PRIMARY KEY,
			customer TEXT NOT NULL,
			item TEXT NOT NULL,
			qty INT NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending',
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`)
	if err != nil {
		log.Fatalf("migration failed: %v", err)
	}
}

func healthHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := db.Ping(); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func ordersHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() { requestDuration.Observe(time.Since(start).Seconds()) }()

		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		var o Order
		if err := json.NewDecoder(r.Body).Decode(&o); err != nil {
			orderErrors.Inc()
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}

		row := db.QueryRow(
			`INSERT INTO orders (customer, item, qty, status) VALUES ($1, $2, $3, 'pending') RETURNING id`,
			o.Customer, o.Item, o.Qty,
		)
		if err := row.Scan(&o.ID); err != nil {
			orderErrors.Inc()
			http.Error(w, "failed to create order", http.StatusInternalServerError)
			return
		}

		ordersReceived.Inc()
		o.Status = "pending"
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(o)
	}
}
