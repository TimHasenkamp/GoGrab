package db_test

// Integration tests against a real, migrated Postgres. Skipped unless
// GOGRAB_TEST_DATABASE_URL is set, e.g.:
//
//	docker compose -f docker-compose.dev.yml up -d
//	go run ./cmd/server migrate up
//	GOGRAB_TEST_DATABASE_URL=postgres://gograb:gograb@localhost:5432/gograb?sslmode=disable go test ./internal/db/

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timhasenkamp/gograb/internal/db"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("GOGRAB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("GOGRAB_TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func signupParams(username string, requireEmpty bool) db.CreateOperatorWithCredentialParams {
	credID := make([]byte, 32)
	_, _ = rand.Read(credID)
	return db.CreateOperatorWithCredentialParams{
		OperatorID:    uuid.New(),
		Username:      username,
		PrfSalt:       bytes.Repeat([]byte{1}, 32),
		RequireEmpty:  requireEmpty,
		CredentialID:  credID,
		PublicKey:     []byte{1},
		Transports:    []string{"internal"},
		Label:         "Primary",
		WrappedMaster: bytes.Repeat([]byte{2}, 48),
		WrapIv:        bytes.Repeat([]byte{3}, 12),
	}
}

func cleanup(t *testing.T, pool *pgxpool.Pool, username string) {
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM operators WHERE username = $1", username)
	})
}

func TestCreateOperatorWithCredential_ConcurrentSameUsername(t *testing.T) {
	pool := testPool(t)
	q := db.New(pool)
	username := "it-" + uuid.NewString()[:8]
	cleanup(t, pool, username)

	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = q.CreateOperatorWithCredential(context.Background(), signupParams(username, false))
		}(i)
	}
	wg.Wait()

	ok := 0
	for _, err := range errs {
		var pgErr *pgconn.PgError
		switch {
		case err == nil:
			ok++
		case errors.As(err, &pgErr) && pgErr.Code == "23505":
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d concurrent signups succeeded, want exactly 1", ok)
	}

	var ops, creds int
	_ = pool.QueryRow(context.Background(), "SELECT count(*) FROM operators WHERE username=$1", username).Scan(&ops)
	_ = pool.QueryRow(context.Background(),
		"SELECT count(*) FROM webauthn_credentials c JOIN operators o ON o.id=c.operator_id WHERE o.username=$1", username).Scan(&creds)
	if ops != 1 || creds != 1 {
		t.Fatalf("operators=%d credentials=%d, want 1/1 (no orphans, no double-binding)", ops, creds)
	}
}

func TestCreateOperatorWithCredential_RequireEmptyRefusesWhenOperatorsExist(t *testing.T) {
	pool := testPool(t)
	q := db.New(pool)
	seed := "it-seed-" + uuid.NewString()[:8]
	cleanup(t, pool, seed)
	if _, err := q.CreateOperatorWithCredential(context.Background(), signupParams(seed, false)); err != nil {
		t.Fatal(err)
	}

	late := "it-late-" + uuid.NewString()[:8]
	cleanup(t, pool, late)
	_, err := q.CreateOperatorWithCredential(context.Background(), signupParams(late, true))
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("err = %v, want pgx.ErrNoRows", err)
	}
	var ops int
	_ = pool.QueryRow(context.Background(), "SELECT count(*) FROM operators WHERE username=$1", late).Scan(&ops)
	if ops != 0 {
		t.Fatal("refused bootstrap must not leave an operator row")
	}
}
