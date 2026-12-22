package api

import (
	"log/slog"
	"net/http"
	"time"
)

// Handler returns the HTTP handler with all routes and middleware.
// Routing uses Go's standard library (Go 1.22+ supports "METHOD /path/{param}").
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/flights", s.listFlights)
	mux.HandleFunc("GET /api/flights/{flightId}/seats", s.flightSeats)
	mux.HandleFunc("POST /api/orders", s.createOrder)
	mux.HandleFunc("GET /api/orders/{orderId}", s.getOrder)
	mux.HandleFunc("PUT /api/orders/{orderId}/seats", s.setSeats)
	mux.HandleFunc("POST /api/orders/{orderId}/payment", s.submitPayment)
	mux.HandleFunc("POST /api/debug/reset", s.debugReset)

	return withLogging(s.logger, withCORS(withServerTime(mux)))
}

// withServerTime adds the X-Server-Time header to every response. The
// browser compares it with its own clock to show an accurate countdown even
// if the user's computer clock is a bit off.
//
// The time is taken when the response is sent, not when the request
// arrives: a request may wait on Temporal for a while, and the header should
// be as close as possible to the moment the browser receives it.
func withServerTime(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&serverTimeWriter{ResponseWriter: w}, r)
	})
}

// serverTimeWriter sets X-Server-Time just before the status line is written.
type serverTimeWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *serverTimeWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.Header().Set("X-Server-Time", time.Now().UTC().Format(time.RFC3339Nano))
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *serverTimeWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

// withCORS allows the Vite dev server (localhost:5173) to call the API
// directly. Normally not needed, because Vite proxies /api, but handy when
// testing from the browser without the proxy.
func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin == "http://localhost:5173" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Expose-Headers", "X-Server-Time")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// statusRecorder remembers the status code so the logger can print it.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// withLogging logs one line per request: method, path, status, duration.
func withLogging(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		logger.Info("HTTP", "method", r.Method, "path", r.URL.Path, "status", rec.status,
			"took", time.Since(start).Round(time.Millisecond))
	})
}
