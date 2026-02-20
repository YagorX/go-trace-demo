package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

func main() {
	ctx := context.Background()
	tp, shutdownTracing := initTracer(ctx)
	defer shutdownTracing(ctx)

	otel.SetTracerProvider(tp)

	otel.SetTextMapPropagator(propagation.TraceContext{})

	app, err := NewApp(ctx)
	if err != nil {
		log.Fatalf("Failed to initialize app: %v", err)
	}
	defer app.Close()

	mux := http.NewServeMux()
	// get a user by id
	mux.Handle("/user", otelhttp.NewHandler(http.HandlerFunc(app.getUserHandler), "GET /user"))
	// create a new user
	mux.Handle("/create", otelhttp.NewHandler(http.HandlerFunc(app.createUserHandler), "POST /create"))

	srv := &http.Server{
		Addr:    ":8081", // Fixed: was :8081 in log message
		Handler: mux,
	}

	go func() {
		log.Println("HTTP listening on :8081")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("ListenAndServe: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
