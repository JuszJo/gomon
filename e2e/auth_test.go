//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/JuszJo/api-reliability/internal/token"
)

func uniqueEmail(prefix string) string {
	return fmt.Sprintf("%s-%d@example.com", prefix, time.Now().UnixNano())
}

func deleteUserByEmail(t *testing.T, env *testEnv, email string) {
	t.Helper()
	t.Cleanup(func() {
		_, _ = env.pool.Exec(context.Background(), `DELETE FROM users WHERE LOWER(email) = LOWER($1)`, strings.TrimSpace(email))
	})
}

func postJSON(t *testing.T, env *testEnv, path string, payload any) (*http.Response, string) {
	t.Helper()
	var buf bytes.Buffer
	if s, ok := payload.(string); ok {
		buf.WriteString(s)
	} else {
		if err := json.NewEncoder(&buf).Encode(payload); err != nil {
			t.Fatalf("encode json: %v", err)
		}
	}
	req, err := http.NewRequest(http.MethodPost, env.server.URL+path, &buf)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.client.Do(req)
	if err != nil {
		t.Fatalf("request %s failed: %v", path, err)
	}
	return resp, readBody(t, resp)
}

func decodeEnvelopeData(t *testing.T, body string) map[string]any {
	t.Helper()
	var env struct {
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode response json %q: %v", body, err)
	}
	if env.Message != "success" {
		t.Fatalf("expected message=success, got %q (body=%q)", env.Message, body)
	}
	return env.Data
}

func decodeErrorField(t *testing.T, body string) string {
	t.Helper()
	var env struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode error json %q: %v", body, err)
	}
	return env.Error
}

// TC-A1: Successful signup (with whitespace/mixed-case normalization, no password_hash leaked)
func TestAuthSignupSuccess(t *testing.T) {
	env := newTestEnv(t, "development")
	baseEmail := uniqueEmail("e2e-a1")
	deleteUserByEmail(t, env, baseEmail)

	resp, body := postJSON(t, env, "/signup", map[string]any{
		"first_name": "  Alice  ",
		"last_name":  "  Smith  ",
		"email":      "  " + strings.ToUpper(baseEmail) + "  ",
		"password":   "StrongPass123!",
		"country":    "  US  ",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d (body=%q)", resp.StatusCode, body)
	}

	data := decodeEnvelopeData(t, body)
	if data["id"] == "" || data["id"] == nil {
		t.Fatalf("expected non-empty id, got %v", data["id"])
	}
	if data["first_name"] != "Alice" {
		t.Fatalf("expected trimmed first_name %q, got %v", "Alice", data["first_name"])
	}
	if data["last_name"] != "Smith" {
		t.Fatalf("expected trimmed last_name %q, got %v", "Smith", data["last_name"])
	}
	if data["email"] != strings.ToLower(baseEmail) {
		t.Fatalf("expected normalized email %q, got %v", strings.ToLower(baseEmail), data["email"])
	}
	if data["role"] != "user" {
		t.Fatalf("expected role %q, got %v", "user", data["role"])
	}
	if data["country"] != "US" {
		t.Fatalf("expected trimmed country %q, got %v", "US", data["country"])
	}
	if data["created_at"] == nil {
		t.Fatalf("expected created_at in response, got %+v", data)
	}
	if _, leaked := data["password_hash"]; leaked {
		t.Fatalf("password_hash must not be returned in response")
	}
}

// TC-A2: Signup with blank or omitted country
func TestAuthSignupBlankOrOmittedCountry(t *testing.T) {
	env := newTestEnv(t, "development")

	cases := []struct {
		name    string
		country any
		include bool
	}{
		{name: "blank whitespace country", country: "   ", include: true},
		{name: "omitted country", include: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			email := uniqueEmail("e2e-a2")
			deleteUserByEmail(t, env, email)

			payload := map[string]any{
				"first_name": "Bob",
				"last_name":  "Jones",
				"email":      email,
				"password":   "StrongPass123!",
			}
			if tc.include {
				payload["country"] = tc.country
			}

			resp, body := postJSON(t, env, "/signup", payload)
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("expected 201, got %d (body=%q)", resp.StatusCode, body)
			}

			data := decodeEnvelopeData(t, body)
			if data["country"] != nil {
				t.Fatalf("expected null country, got %v", data["country"])
			}

			var dbCountry *string
			if err := env.pool.QueryRow(context.Background(),
				`SELECT country FROM users WHERE LOWER(email) = LOWER($1)`, email,
			).Scan(&dbCountry); err != nil {
				t.Fatalf("query user country: %v", err)
			}
			if dbCountry != nil {
				t.Fatalf("expected NULL country in DB, got %q", *dbCountry)
			}
		})
	}
}

// TC-A3: Duplicate email (case-insensitive)
func TestAuthSignupDuplicateEmail(t *testing.T) {
	env := newTestEnv(t, "development")
	email := uniqueEmail("e2e-a3")
	deleteUserByEmail(t, env, email)

	resp, body := postJSON(t, env, "/signup", map[string]any{
		"first_name": "Carol",
		"last_name":  "Lee",
		"email":      strings.ToLower(email),
		"password":   "StrongPass123!",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("initial signup expected 201, got %d (body=%q)", resp.StatusCode, body)
	}

	resp, body = postJSON(t, env, "/signup", map[string]any{
		"first_name": "Carol",
		"last_name":  "Lee",
		"email":      strings.ToUpper(email),
		"password":   "StrongPass123!",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate signup expected 409, got %d (body=%q)", resp.StatusCode, body)
	}
	if errMsg := decodeErrorField(t, body); errMsg != "email already exists" {
		t.Fatalf("expected error %q, got %q", "email already exists", errMsg)
	}
}

// TC-A4: Signup validation failures
func TestAuthSignupValidationFailures(t *testing.T) {
	env := newTestEnv(t, "development")

	cases := []struct {
		name    string
		payload any
	}{
		{name: "malformed json", payload: `{not valid json`},
		{name: "missing first_name", payload: map[string]any{"last_name": "Doe", "email": uniqueEmail("e2e-a4"), "password": "StrongPass123!"}},
		{name: "missing last_name", payload: map[string]any{"first_name": "Jane", "email": uniqueEmail("e2e-a4"), "password": "StrongPass123!"}},
		{name: "missing email", payload: map[string]any{"first_name": "Jane", "last_name": "Doe", "password": "StrongPass123!"}},
		{name: "password too short", payload: map[string]any{"first_name": "Jane", "last_name": "Doe", "email": uniqueEmail("e2e-a4"), "password": "short"}},
		{name: "invalid email foo", payload: map[string]any{"first_name": "Jane", "last_name": "Doe", "email": "foo", "password": "StrongPass123!"}},
		{name: "invalid email display name", payload: map[string]any{"first_name": "Jane", "last_name": "Doe", "email": "Display <a@b.com>", "password": "StrongPass123!"}},
		{name: "invalid email leading dot domain", payload: map[string]any{"first_name": "Jane", "last_name": "Doe", "email": "a@.com", "password": "StrongPass123!"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := postJSON(t, env, "/signup", tc.payload)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d (body=%q)", resp.StatusCode, body)
			}
			if decodeErrorField(t, body) == "" {
				t.Fatalf("expected non-empty error field in %q", body)
			}
		})
	}
}

// TC-A5, TC-A6, TC-A7, TC-A8: Login, Profile, and Auth Middleware
func TestAuthLoginProfileAndMiddleware(t *testing.T) {
	env := newTestEnv(t, "development")
	email := uniqueEmail("e2e-a5")
	password := "StrongPass123!"
	deleteUserByEmail(t, env, email)

	signupResp, signupBody := postJSON(t, env, "/signup", map[string]any{
		"first_name": "Dave",
		"last_name":  "Brown",
		"email":      email,
		"password":   password,
		"country":    "UK",
	})
	if signupResp.StatusCode != http.StatusCreated {
		t.Fatalf("signup expected 201, got %d (body=%q)", signupResp.StatusCode, signupBody)
	}
	signupData := decodeEnvelopeData(t, signupBody)
	userID, _ := signupData["id"].(string)

	// TC-A5: Successful login with mixed case + surrounding spaces
	var authToken string
	t.Run("TC-A5 successful login", func(t *testing.T) {
		resp, body := postJSON(t, env, "/login", map[string]any{
			"email":    "  " + strings.ToUpper(email) + "  ",
			"password": password,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		tok, ok := data["token"].(string)
		if !ok || tok == "" {
			t.Fatalf("expected non-empty token, got %v", data["token"])
		}
		authToken = tok
		user, ok := data["user"].(map[string]any)
		if !ok {
			t.Fatalf("expected user object, got %T", data["user"])
		}
		if user["email"] != strings.ToLower(email) || user["id"] != userID {
			t.Fatalf("unexpected user object: %+v", user)
		}
		if _, leaked := user["password_hash"]; leaked {
			t.Fatalf("password_hash must not be returned in login user object")
		}
	})

	// TC-A6: Login failures
	t.Run("TC-A6 login failures", func(t *testing.T) {
		cases := []struct {
			name       string
			payload    any
			wantStatus int
			wantErr    string
		}{
			{name: "wrong password", payload: map[string]any{"email": email, "password": "WrongPassword!"}, wantStatus: http.StatusUnauthorized, wantErr: "invalid credentials"},
			{name: "unknown email", payload: map[string]any{"email": uniqueEmail("e2e-missing"), "password": password}, wantStatus: http.StatusUnauthorized, wantErr: "invalid credentials"},
			{name: "invalid email format", payload: map[string]any{"email": "not-an-email", "password": password}, wantStatus: http.StatusBadRequest},
			{name: "empty fields", payload: map[string]any{"email": "", "password": ""}, wantStatus: http.StatusBadRequest},
			{name: "malformed json", payload: `{bad`, wantStatus: http.StatusBadRequest},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				resp, body := postJSON(t, env, "/login", tc.payload)
				if resp.StatusCode != tc.wantStatus {
					t.Fatalf("expected %d, got %d (body=%q)", tc.wantStatus, resp.StatusCode, body)
				}
				errMsg := decodeErrorField(t, body)
				if errMsg == "" {
					t.Fatalf("expected non-empty error field in %q", body)
				}
				if tc.wantErr != "" && errMsg != tc.wantErr {
					t.Fatalf("expected error %q, got %q", tc.wantErr, errMsg)
				}
			})
		}
	})

	// TC-A7: Authenticated profile fetch
	t.Run("TC-A7 authenticated profile fetch", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, env.server.URL+"/profile", nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+authToken)
		resp, err := env.client.Do(req)
		if err != nil {
			t.Fatalf("GET /profile failed: %v", err)
		}
		body := readBody(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		if data["id"] != userID || data["email"] != strings.ToLower(email) || data["first_name"] != "Dave" || data["country"] != "UK" {
			t.Fatalf("profile mismatch: %+v", data)
		}
		if _, leaked := data["password_hash"]; leaked {
			t.Fatalf("password_hash must not be returned in profile")
		}
	})

	// TC-A8: Auth middleware rejections on /profile and spot-check on /projects
	t.Run("TC-A8 auth middleware rejections", func(t *testing.T) {
		expiredToken, err := token.CreateToken(env.cfg.JWTSecret, userID, "user", -1*time.Hour)
		if err != nil {
			t.Fatalf("create expired token: %v", err)
		}

		cases := []struct {
			name   string
			header string
		}{
			{name: "missing header", header: ""},
			{name: "non-Bearer scheme", header: "Basic " + authToken},
			{name: "empty Bearer token", header: "Bearer   "},
			{name: "malformed JWT", header: "Bearer not.a.valid.jwt"},
			{name: "tampered JWT", header: "Bearer " + authToken + "tampered"},
			{name: "expired JWT", header: "Bearer " + expiredToken},
		}

		for _, path := range []string{"/profile", "/projects"} {
			for _, tc := range cases {
				t.Run(path+" "+tc.name, func(t *testing.T) {
					req, err := http.NewRequest(http.MethodGet, env.server.URL+path, nil)
					if err != nil {
						t.Fatalf("build request: %v", err)
					}
					if tc.header != "" {
						req.Header.Set("Authorization", tc.header)
					}
					resp, err := env.client.Do(req)
					if err != nil {
						t.Fatalf("GET %s failed: %v", path, err)
					}
					body := readBody(t, resp)
					if resp.StatusCode != http.StatusUnauthorized {
						t.Fatalf("expected 401, got %d (body=%q)", resp.StatusCode, body)
					}
					if decodeErrorField(t, body) == "" {
						t.Fatalf("expected non-empty error field in %q", body)
					}
				})
			}
		}
	})
}
