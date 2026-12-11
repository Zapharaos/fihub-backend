package handlers

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/gen/go/healthpb"
)

// healthCheckedServices lists the gRPC services whose health is reported by /health
// (the names registered by the health service, identical in monolith and microservices modes).
var healthCheckedServices = []string{"USER", "AUTH", "SECURITY", "BROKER", "TRANSACTION", "SYNC", "PRICING", "PORTFOLIO"}

// healthServingStatus is the status reported by a healthy service.
const healthServingStatus = "SERVING"

// HealthCheckHandler answers OK when every backend service is serving, 503 otherwise.
func HealthCheckHandler(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	for _, name := range healthCheckedServices {
		status, err := clients.C().Health().CheckHealth(ctx, &healthpb.HealthRequest{ServiceName: name})
		if err != nil || status.GetStatus() != healthServingStatus {
			log.Printf("Health check failed: service %s, status %q, error %v", name, status.GetStatus(), err)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}

	// Write the response
	if _, err := w.Write([]byte("OK")); err != nil {
		log.Printf("Unable to write response: %v", err)
	}
}

// LivenessHandler answers OK as long as the process is running (/healthz). It checks no dependency, so an
// orchestrator never restarts the gateway because a downstream service or database is down.
func LivenessHandler(w http.ResponseWriter, _ *http.Request) {
	if _, err := w.Write([]byte("OK")); err != nil {
		log.Printf("Unable to write response: %v", err)
	}
}

// ReadinessHandler answers OK when the gateway can serve traffic (/readyz): every downstream gRPC service,
// whose health already reflects its own database, must be serving.
func ReadinessHandler(w http.ResponseWriter, r *http.Request) {
	HealthCheckHandler(w, r)
}
