package webauthn

import (
	"bytes"
	"testing"
	"time"

	gowebauthn "github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
)

func sampleSignup() SignupState {
	return SignupState{
		Session: gowebauthn.SessionData{
			Challenge: "chal",
			UserID:    []byte{1, 2, 3},
			Expires:   time.Now().Add(5 * time.Minute),
		},
		OperatorID: uuid.New(),
		Username:   "alice",
		Email:      "alice@example.com",
		PrfSalt:    bytes.Repeat([]byte{7}, 32),
	}
}

func TestSignupState_Roundtrip(t *testing.T) {
	svc := newTestService(t)
	in := sampleSignup()
	tok, err := svc.PackSignup(in)
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	out, err := svc.UnpackSignup(tok)
	if err != nil {
		t.Fatalf("unpack: %v", err)
	}
	if out.OperatorID != in.OperatorID || out.Username != in.Username || out.Email != in.Email ||
		!bytes.Equal(out.PrfSalt, in.PrfSalt) || out.Session.Challenge != in.Session.Challenge {
		t.Fatalf("mismatch: %+v vs %+v", out, in)
	}
}

func TestSignupState_RejectsExpired(t *testing.T) {
	svc := newTestService(t)
	in := sampleSignup()
	in.Session.Expires = time.Now().Add(-time.Second)
	tok, _ := svc.PackSignup(in)
	if _, err := svc.UnpackSignup(tok); err == nil {
		t.Fatal("expected expiry error")
	}
}

func TestSignupState_RejectsTampered(t *testing.T) {
	svc := newTestService(t)
	tok, _ := svc.PackSignup(sampleSignup())
	b := []byte(tok)
	b[len(b)/2] ^= 1
	if _, err := svc.UnpackSignup(string(b)); err == nil {
		t.Fatal("expected tamper error")
	}
}

// Domain separation: a login/register ceremony token must not be accepted
// as a signup token and vice versa, even though both use the same key.
func TestSignupState_NotInterchangeableWithSessionToken(t *testing.T) {
	svc := newTestService(t)
	loginTok, err := svc.PackSession(&gowebauthn.SessionData{Challenge: "x", Expires: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UnpackSignup(loginTok); err == nil {
		t.Fatal("session token accepted as signup token")
	}
	signupTok, _ := svc.PackSignup(sampleSignup())
	if _, err := svc.UnpackSession(signupTok); err == nil {
		t.Fatal("signup token accepted as session token")
	}
}

func TestSignupState_OperatorView(t *testing.T) {
	in := sampleSignup()
	op := in.Operator()
	if op.ID != in.OperatorID || op.Username != in.Username || !bytes.Equal(op.PrfSalt, in.PrfSalt) {
		t.Fatalf("Operator() = %+v", op)
	}
}
