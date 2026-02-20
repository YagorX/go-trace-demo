package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"strconv"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/XSAM/otelsql"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

var tracer = otel.Tracer("users-service")

type App struct {
	db  *sql.DB
	rdb *redis.Client
}

type User struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func NewApp(ctx context.Context) (*App, error) {
	// Postgres
	dsn := getenv("PG_DSN", "postgres://postgres:postgres@localhost:5432/app?sslmode=disable")
	driverName, err := otelsql.Register("pgx",
		otelsql.WithAttributes(
			attribute.String("db.system", "postgresql"),
		),
	)
	if err != nil {
		return nil, err
	}

	db, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, err
	}

	if err := initSchema(ctx, db); err != nil {
		return nil, err
	}

	// Redis
	rdb := redis.NewClient(&redis.Options{
		Addr: getenv("REDIS_ADDR", "localhost:6379"),
	})

	if err := redisotel.InstrumentTracing(rdb); err != nil {
		log.Printf("redis tracing instrumentation failed: %v", err)
	}

	return &App{
		db:  db,
		rdb: rdb,
	}, nil
}

func (a *App) getUserHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	span := trace.SpanFromContext(ctx)
	idStr := r.URL.Query().Get("id")
	if idStr == "" {
		span.RecordError(errors.New("missing id parameter"))
		span.SetStatus(codes.Error, "missing id parameter")
		http.Error(w, "missing id", http.StatusBadRequest)
		return
	}

	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "invalid id parameter")
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}

	span.SetAttributes(attribute.Int64("user.id", id))

	// Calling Redis
	cacheKey := fmt.Sprintf("user:%d", id)
	ctxCache, cacheSpan := tracer.Start(ctx, "redis.cache_lookup",
		trace.WithAttributes(
			attribute.String("cache.key", cacheKey),
		))

	time.Sleep(10 * time.Millisecond)

	if b, err := a.rdb.Get(ctxCache, cacheKey).Bytes(); err == nil {
		cacheSpan.SetAttributes(attribute.Bool("cache.hit", true))
		cacheSpan.End()

		span.SetAttributes(attribute.String("cache.status", "hit"))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cache", "hit")
		_, _ = w.Write(b)
		return
	}

	cacheSpan.SetAttributes(attribute.Bool("cache.hit", false))
	cacheSpan.End()

	// Calling DB
	ctxDB, dbSpan := tracer.Start(ctx, "postgres.query_user",
		trace.WithAttributes(
			attribute.Int64("db.user_id", id),
		))

	time.Sleep(200 * time.Millisecond)

	var u User
	row := a.db.QueryRowContext(ctxDB, "SELECT id, name FROM users WHERE id=$1", id)
	if err := row.Scan(&u.ID, &u.Name); err != nil {
		dbSpan.RecordError(err)
		dbSpan.SetStatus(codes.Error, "user not found")
		dbSpan.End()

		span.SetStatus(codes.Error, "user not found")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	dbSpan.SetAttributes(attribute.String("user.name", u.Name))
	dbSpan.End()

	body, _ := json.Marshal(u)
	log.Printf("Calling transaction service for user %d", u.ID)

	// Call transactions-service
	client := &http.Client{
		Transport: otelhttp.NewTransport(http.DefaultTransport),
		Timeout:   2 * time.Second,
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://app1:8080/transaction", nil)
	if err != nil {
		log.Printf("Failed to create request: %v", err)
	} else {
		resp, err := client.Do(req)
		if err != nil {
			log.Printf("Transaction service call failed: %v", err)
		} else {
			resp.Body.Close()
			log.Printf("Transaction service returned status: %d", resp.StatusCode)
		}
	}

	// Calling Redis to write cache
	ctx, writeSpan := tracer.Start(ctx, "redis.cache_write",
		trace.WithAttributes(
			attribute.String("cache.key", cacheKey),
			attribute.Int("cache.ttl_seconds", 30),
		))

	time.Sleep(5 * time.Millisecond)
	if err := a.rdb.Set(ctx, cacheKey, body, 30*time.Second).Err(); err != nil {
		writeSpan.RecordError(err)
		writeSpan.SetStatus(codes.Error, "cache write failed")
	}
	writeSpan.End()

	span.SetAttributes(attribute.String("cache.status", "miss"))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Cache", "miss")
	_, _ = w.Write(body)
}

func (a *App) createUserHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	span := trace.SpanFromContext(ctx)
	name := fmt.Sprintf("user-%d", rand.Intn(100000))
	span.SetAttributes(attribute.String("user.name", name))

	ctx, dbSpan := tracer.Start(ctx, "postgres.insert_user",
		trace.WithAttributes(
			attribute.String("db.operation", "INSERT"),
			attribute.String("user.name", name),
		))

	time.Sleep(300 * time.Millisecond)

	var id int64
	if err := a.db.QueryRowContext(ctx,
		"INSERT INTO users(name) VALUES($1) RETURNING id", name).Scan(&id); err != nil {
		dbSpan.RecordError(err)
		dbSpan.SetStatus(codes.Error, "insert failed")
		dbSpan.End()

		span.SetStatus(codes.Error, "insert failed")
		http.Error(w, "insert failed", http.StatusInternalServerError)
		return
	}

	dbSpan.SetAttributes(attribute.Int64("user.id", id))
	dbSpan.End()

	span.SetAttributes(attribute.Int64("user.id", id))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(User{ID: id, Name: name})
}

func (a *App) Close() {
	_ = a.db.Close()
	_ = a.rdb.Close()
}

func initSchema(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS users (
    id   BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL
);
`)
	return err
}
