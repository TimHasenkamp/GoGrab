package handlers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timhasenkamp/gograb/internal/db"
	"github.com/timhasenkamp/gograb/internal/session"
	gogwebauthn "github.com/timhasenkamp/gograb/internal/webauthn"
)

// --- fakeDB extensions used by auth tests ---

func (f *fakeDB) CountOperators(_ context.Context) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return int32(len(f.operators)), nil
}

func (f *fakeDB) ListCredentialsByOperator(_ context.Context, opID uuid.UUID) ([]db.WebauthnCredential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.creds[opID], nil
}

func (f *fakeDB) GetOperatorByID(_ context.Context, id uuid.UUID) (db.Operator, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, op := range f.operators {
		if op.ID == id {
			return op, nil
		}
	}
	if f.getOpErr != nil {
		return db.Operator{}, f.getOpErr
	}
	return db.Operator{}, pgx.ErrNoRows
}

func newAuthTestDeps(t *testing.T, policy SignupPolicy) (*Deps, *fakeDB) {
	t.Helper()
	deps, fdb := newTestDeps()
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	wa, err := gogwebauthn.New(gogwebauthn.Config{
		RPDisplayName: "test", RPID: "localhost",
		RPOrigins: []string{"http://localhost:8080"}, SessionSecret: secret,
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := session.NewManager(secret, false)
	if err != nil {
		t.Fatal(err)
	}
	deps.WithAuth(&AuthDeps{WebAuthn: wa})
	deps.WithSession(&SessionDeps{Manager: mgr, Signup: policy})
	return deps, fdb
}

func seedOperator(fdb *fakeDB, username string) db.Operator {
	op := db.Operator{ID: uuid.New(), Username: username, PrfSalt: bytes.Repeat([]byte{1}, 32)}
	fdb.mu.Lock()
	fdb.operators[username] = op
	fdb.mu.Unlock()
	return op
}

func postJSON(t *testing.T, h http.HandlerFunc, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw)))
	return rec
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	return e.Error
}

// --- policy ---

func TestSignupPolicy_Decide(t *testing.T) {
	tests := []struct {
		name         string
		policy       SignupPolicy
		operators    int32
		presented    string
		wantErr      string // "" = allowed
		wantRequire0 bool
	}{
		{"closed, empty instance → bootstrap", SignupPolicy{}, 0, "", "", true},
		{"closed, has operators → denied", SignupPolicy{}, 1, "", "signup_disabled", false},
		{"open, has operators → allowed", SignupPolicy{Open: true}, 5, "", "", false},
		{"invite set, none presented, empty instance → denied", SignupPolicy{InviteToken: "s3cret"}, 0, "", "invite_required", false},
		{"invite set, wrong token → denied", SignupPolicy{InviteToken: "s3cret"}, 3, "nope", "invite_required", false},
		{"invite set, correct token → allowed", SignupPolicy{InviteToken: "s3cret"}, 3, "s3cret", "", false},
		{"invite set + open still needs token", SignupPolicy{Open: true, InviteToken: "s3cret"}, 3, "", "invite_required", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireEmpty, code := tt.policy.decide(tt.operators, tt.presented)
			if code != tt.wantErr {
				t.Fatalf("code = %q, want %q", code, tt.wantErr)
			}
			if code == "" && requireEmpty != tt.wantRequire0 {
				t.Fatalf("requireEmpty = %v, want %v", requireEmpty, tt.wantRequire0)
			}
		})
	}
}

// --- signup/begin ---

func TestAuthSignupBegin_Policy(t *testing.T) {
	tests := []struct {
		name     string
		policy   SignupPolicy
		seed     []string
		body     map[string]any
		wantCode int
		wantErr  string
	}{
		{"bootstrap on empty instance", SignupPolicy{}, nil, map[string]any{"username": "alice"}, 200, ""},
		{"closed once an operator exists", SignupPolicy{}, []string{"bob"}, map[string]any{"username": "alice"}, 403, "signup_disabled"},
		{"open signup", SignupPolicy{Open: true}, []string{"bob"}, map[string]any{"username": "alice"}, 200, ""},
		{"username taken", SignupPolicy{Open: true}, []string{"alice"}, map[string]any{"username": "alice"}, 409, "username_taken"},
		{"invite missing", SignupPolicy{InviteToken: "tok"}, nil, map[string]any{"username": "alice"}, 403, "invite_required"},
		{"invite ok", SignupPolicy{InviteToken: "tok"}, []string{"bob"}, map[string]any{"username": "alice", "invite_token": "tok"}, 200, ""},
		{"bad username", SignupPolicy{Open: true}, nil, map[string]any{"username": "A!"}, 400, "bad_username"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, fdb := newAuthTestDeps(t, tt.policy)
			for _, u := range tt.seed {
				seedOperator(fdb, u)
			}
			before := len(fdb.operators)

			rec := postJSON(t, deps.AuthSignupBegin, tt.body)

			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tt.wantCode, rec.Body.String())
			}
			if tt.wantErr != "" && errCode(t, rec) != tt.wantErr {
				t.Fatalf("error = %q, want %q", errCode(t, rec), tt.wantErr)
			}
			if len(fdb.operators) != before {
				t.Fatal("signup/begin must not write operator rows")
			}
			if tt.wantCode == 200 {
				var resp registerBeginResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.SessionToken == "" || resp.PRFSaltB64 == "" {
					t.Fatalf("bad begin response: %s", rec.Body.String())
				}
				st, err := deps.auth.WebAuthn.UnpackSignup(resp.SessionToken)
				if err != nil {
					t.Fatalf("token is not a signup token: %v", err)
				}
				if st.Username != "alice" || st.RequireEmpty != (len(tt.seed) == 0 && tt.policy.InviteToken == "" && !tt.policy.Open) {
					t.Fatalf("sealed state wrong: %+v", st)
				}
			}
		})
	}
}

func TestAuthSignupFinish_RejectsNonSignupToken(t *testing.T) {
	deps, _ := newAuthTestDeps(t, SignupPolicy{})
	loginTok, err := deps.auth.WebAuthn.PackSession(nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := postJSON(t, deps.AuthSignupFinish, map[string]any{
		"username":            "alice",
		"credential_response": json.RawMessage(`{}`),
		"session_token":       loginTok,
		"wrapped_master_b64":  b64(bytes.Repeat([]byte{1}, 48)),
		"wrap_iv_b64":         b64(bytes.Repeat([]byte{2}, 12)),
	})
	if rec.Code != http.StatusBadRequest || errCode(t, rec) != "bad_session" {
		t.Fatalf("status=%d code=%q", rec.Code, errCode(t, rec))
	}
}

func TestSignupInsertError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantErr  string
	}{
		{"no row: instance no longer empty", pgx.ErrNoRows, 403, "signup_disabled"},
		{"username unique violation", &pgconn.PgError{Code: "23505", ConstraintName: "operators_username_key"}, 409, "username_taken"},
		{"wrapped unique violation", fmt.Errorf("insert: %w", &pgconn.PgError{Code: "23505", ConstraintName: "operators_username_key"}), 409, "username_taken"},
		{"credential id reused", &pgconn.PgError{Code: "23505", ConstraintName: "webauthn_credentials_credential_id_key"}, 409, "credential_exists"},
		{"other db error", errors.New("boom"), 500, "internal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, code := signupInsertError(tt.err)
			if status != tt.wantCode || code != tt.wantErr {
				t.Fatalf("got %d/%q, want %d/%q", status, code, tt.wantCode, tt.wantErr)
			}
		})
	}
}

func TestAuthSignupStatus(t *testing.T) {
	tests := []struct {
		name   string
		policy SignupPolicy
		seed   bool
		want   signupStatusResponse
	}{
		{"fresh instance", SignupPolicy{}, false, signupStatusResponse{Available: true, Bootstrap: true}},
		{"closed", SignupPolicy{}, true, signupStatusResponse{}},
		{"open", SignupPolicy{Open: true}, true, signupStatusResponse{Available: true}},
		{"invite", SignupPolicy{InviteToken: "x"}, true, signupStatusResponse{Available: true, InviteRequired: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, fdb := newAuthTestDeps(t, tt.policy)
			if tt.seed {
				seedOperator(fdb, "bob")
			}
			rec := httptest.NewRecorder()
			deps.AuthSignupStatus(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			var got signupStatusResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// --- login ---

// Unknown users and users without credentials must be indistinguishable.
func TestAuthLoginBegin_NoUserEnumeration(t *testing.T) {
	deps, fdb := newAuthTestDeps(t, SignupPolicy{})
	seedOperator(fdb, "ghost") // exists, but no credentials

	a := postJSON(t, deps.AuthLoginBegin, map[string]any{"username": "nobody"})
	b := postJSON(t, deps.AuthLoginBegin, map[string]any{"username": "ghost"})

	if a.Code != b.Code || a.Body.String() != b.Body.String() {
		t.Fatalf("responses differ:\n unknown: %d %s\n no-cred: %d %s", a.Code, a.Body, b.Code, b.Body)
	}
	if a.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", a.Code)
	}
}

// --- session middleware ---

func TestSessionMiddleware_TransientDBErrorKeepsCookie(t *testing.T) {
	deps, fdb := newAuthTestDeps(t, SignupPolicy{})
	fdb.getOpErr = errors.New("connection reset")
	s := deps.sessionDeps.Manager.Issue(uuid.New())
	setRec := httptest.NewRecorder()
	deps.sessionDeps.Manager.SetCookie(setRec, s)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, c := range setRec.Result().Cookies() {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	deps.SessionMiddleware(true)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("handler must not run")
	})).ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 on transient DB error", rec.Code)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("cookie must not be cleared on a transient DB error")
	}
}
