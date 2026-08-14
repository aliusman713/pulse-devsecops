// worker polls Postgres for pending orders, processes them, and marks them
// "completed" or "failed". It exposes /metrics for Prometheus and /healthz
// for probes. It can be scaled independently of order-api.
package main

import (
	"database/sql"
	"log"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"time"

	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	processed = promauto.NewCounter(prometheus.CounterOpts{
		Name: "pulse_orders_processed_total",
		Help: "Total orders successfully processed",
	})
	failed = promauto.NewCounter(prometheus.CounterOpts{
		Name: "pulse_orders_failed_total",
		Help: "Total orders that failed processing",
	})
)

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

	go serveHealthAndMetrics()

	errorRate := envInt("ERROR_RATE_PERCENT", 0) // used to simulate failures for rollout demos

	for {
		if err := processOnePending(db, errorRate); err != nil {
			log.Printf("process loop error: %v", err)
		}
		time.Sleep(2 * time.Second)
	}
}

func serveHealthAndMetrics() {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("/metrics", promhttp.Handler())
	log.Println("worker metrics listening on :9090")
	log.Fatal(http.ListenAndServe(":9090", mux))
}

func processOnePending(db *sql.DB, errorRatePercent int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var id int64
	row := tx.QueryRow(`SELECT id FROM orders WHERE status = 'pending' ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED`)
	if err := row.Scan(&id); err != nil {
		if err == sql.ErrNoRows {
			return tx.Commit()
		}
		return err
	}

	status := "completed"
	if errorRatePercent > 0 && rand.Intn(100) < errorRatePercent {
		status = "failed"
	}

	if _, err := tx.Exec(`UPDATE orders SET status = $1 WHERE id = $2`, status, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	if status == "completed" {
		processed.Inc()
	} else {
		failed.Inc()
	}
	return nil
}

func envInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
