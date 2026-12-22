//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func signupAndLogin(t *testing.T, env *testEnv, prefix string) (userID string, token string) {
	t.Helper()
	email := uniqueEmail(prefix)
	password := "StrongPass123!"

	// Register user cleanup first so LIFO t.Cleanup deletes projects before users.
	t.Cleanup(func() {
		_, _ = env.pool.Exec(context.Background(), `DELETE FROM users WHERE LOWER(email) = LOWER($1)`, email)
	})

	resp, body := postJSON(t, env, "/signup", map[string]any{
		"first_name": "Proj",
		"last_name":  "Tester",
		"email":      email,
		"password":   password,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("signup %s expected 201, got %d (body=%q)", prefix, resp.StatusCode, body)
	}
	signupData := decodeEnvelopeData(t, body)
	userID, _ = signupData["id"].(string)

	// Delete any projects belonging to this user before the user row is removed.
	t.Cleanup(func() {
		_, _ = env.pool.Exec(context.Background(), `DELETE FROM projects WHERE user_id = $1`, userID)
	})

	loginResp, loginBody := postJSON(t, env, "/login", map[string]any{
		"email":    email,
		"password": password,
	})
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("login %s expected 200, got %d (body=%q)", prefix, loginResp.StatusCode, loginBody)
	}
	loginData := decodeEnvelopeData(t, loginBody)
	token, _ = loginData["token"].(string)
	if token == "" {
		t.Fatalf("expected non-empty token for %s", prefix)
	}
	return userID, token
}

func doAuthJSON(t *testing.T, env *testEnv, method, path, token string, payload any) (*http.Response, string) {
	t.Helper()
	var buf bytes.Buffer
	if payload != nil {
		if s, ok := payload.(string); ok {
			buf.WriteString(s)
		} else {
			if err := json.NewEncoder(&buf).Encode(payload); err != nil {
				t.Fatalf("encode json: %v", err)
			}
		}
	}
	req, err := http.NewRequest(method, env.server.URL+path, &buf)
	if err != nil {
		t.Fatalf("build request %s %s: %v", method, path, err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := env.client.Do(req)
	if err != nil {
		t.Fatalf("request %s %s failed: %v", method, path, err)
	}
	return resp, readBody(t, resp)
}

// TC-P1..TC-P7: Projects CRUD, slug generation, isolation, and base config
func TestProjectsE2E(t *testing.T) {
	env := newTestEnv(t, "development")
	userAID, tokenA := signupAndLogin(t, env, "e2e-proj-a")
	_, tokenB := signupAndLogin(t, env, "e2e-proj-b")

	var project1ID, project2ID, project3ID string

	// TC-P1: Create project & slug generation
	t.Run("TC-P1 create project and slug generation", func(t *testing.T) {
		resp, body := doAuthJSON(t, env, http.MethodPost, "/projects", tokenA, map[string]any{
			"name": "  My_Test API! ",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		project1ID, _ = data["id"].(string)
		if project1ID == "" {
			t.Fatalf("expected non-empty id, got %+v", data)
		}
		if data["user_id"] != userAID {
			t.Fatalf("expected user_id %q, got %v", userAID, data["user_id"])
		}
		if data["name"] != "  My_Test API! " {
			t.Fatalf("unexpected name %v", data["name"])
		}
		if data["slug"] != "my-test-api" {
			t.Fatalf("expected slug %q, got %v", "my-test-api", data["slug"])
		}
		if data["type"] != "api" {
			t.Fatalf("expected type %q, got %v", "api", data["type"])
		}
		if data["created_at"] == nil || data["updated_at"] == nil {
			t.Fatalf("expected created_at and updated_at, got %+v", data)
		}
	})

	// TC-P2: Duplicate project name slug collision
	t.Run("TC-P2 duplicate name slug collision", func(t *testing.T) {
		resp, body := doAuthJSON(t, env, http.MethodPost, "/projects", tokenA, map[string]any{
			"name": "  My_Test API! ",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		project2ID, _ = data["id"].(string)
		if data["slug"] != "my-test-api-2" {
			t.Fatalf("expected slug %q, got %v", "my-test-api-2", data["slug"])
		}

		resp, body = doAuthJSON(t, env, http.MethodPost, "/projects", tokenA, map[string]any{
			"name": "  My_Test API! ",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data3 := decodeEnvelopeData(t, body)
		if data3["slug"] != "my-test-api-3" {
			t.Fatalf("expected slug %q, got %v", "my-test-api-3", data3["slug"])
		}
	})

	// TC-P3: Symbol-only project name fallback slug
	t.Run("TC-P3 symbol-only name fallback slug", func(t *testing.T) {
		resp, body := doAuthJSON(t, env, http.MethodPost, "/projects", tokenA, map[string]any{
			"name": "!!!",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		project3ID, _ = data["id"].(string)
		if data["slug"] != "project" {
			t.Fatalf("expected fallback slug %q, got %v", "project", data["slug"])
		}
	})

	// TC-P4: Create project validation
	t.Run("TC-P4 create project validation", func(t *testing.T) {
		cases := []struct {
			name    string
			payload any
		}{
			{name: "empty name", payload: map[string]any{"name": ""}},
			{name: "malformed json", payload: `{bad json`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				resp, body := doAuthJSON(t, env, http.MethodPost, "/projects", tokenA, tc.payload)
				if resp.StatusCode != http.StatusBadRequest {
					t.Fatalf("expected 400, got %d (body=%q)", resp.StatusCode, body)
				}
				if decodeErrorField(t, body) == "" {
					t.Fatalf("expected non-empty error field in %q", body)
				}
			})
		}
	})

	// TC-P5: List and get projects
	t.Run("TC-P5 list and get projects", func(t *testing.T) {
		resp, body := doAuthJSON(t, env, http.MethodGet, "/projects", tokenA, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /projects expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		var listEnv struct {
			Message string           `json:"message"`
			Data    []map[string]any `json:"data"`
		}
		if err := json.Unmarshal([]byte(body), &listEnv); err != nil {
			t.Fatalf("decode list json: %v", err)
		}
		if listEnv.Message != "success" {
			t.Fatalf("expected message=success, got %q", listEnv.Message)
		}
		ids := map[string]bool{}
		for _, p := range listEnv.Data {
			if id, ok := p["id"].(string); ok {
				ids[id] = true
			}
		}
		for _, want := range []string{project1ID, project2ID, project3ID} {
			if !ids[want] {
				t.Fatalf("expected project %s in list %+v", want, listEnv.Data)
			}
		}

		// Single project fetch
		resp, body = doAuthJSON(t, env, http.MethodGet, "/projects/"+project1ID, tokenA, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /projects/{id} expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		if data["id"] != project1ID || data["slug"] != "my-test-api" {
			t.Fatalf("unexpected project detail: %+v", data)
		}
	})

	// TC-P6: Project ownership isolation & invalid ID
	t.Run("TC-P6 ownership isolation and invalid ID", func(t *testing.T) {
		resp, body := doAuthJSON(t, env, http.MethodGet, "/projects/"+project1ID, tokenB, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("cross-user GET /projects/{id} expected 404, got %d (body=%q)", resp.StatusCode, body)
		}
		var msgEnv struct {
			Message string `json:"message"`
		}
		if err := json.Unmarshal([]byte(body), &msgEnv); err != nil {
			t.Fatalf("decode 404 body %q: %v", body, err)
		}
		if msgEnv.Message != "not found" {
			t.Fatalf("expected message %q, got %q", "not found", msgEnv.Message)
		}

		resp, body = doAuthJSON(t, env, http.MethodGet, "/projects/not-a-uuid", tokenA, nil)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("invalid UUID expected 401 (current handler behavior), got %d (body=%q)", resp.StatusCode, body)
		}
	})

	// TC-P7: Update project base config
	t.Run("TC-P7 update project base config", func(t *testing.T) {
		resp, body := doAuthJSON(t, env, http.MethodPatch, "/projects", tokenA, map[string]any{
			"id":              project1ID,
			"base_url":        "https://example.com",
			"default_headers": map[string]string{"X-Env": "staging"},
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PATCH /projects expected 200, got %d (body=%q)", resp.StatusCode, body)
		}
		data := decodeEnvelopeData(t, body)
		if data["id"] != project1ID || data["base_url"] != "https://example.com" {
			t.Fatalf("unexpected updated project: %+v", data)
		}
		hdrs, ok := data["default_headers"].(map[string]any)
		if !ok || hdrs["X-Env"] != "staging" {
			t.Fatalf("expected default_headers X-Env=staging, got %v", data["default_headers"])
		}

		negCases := []struct {
			name       string
			token      string
			payload    any
			wantStatus int
		}{
			{name: "missing id", token: tokenA, payload: map[string]any{"base_url": "https://example.com", "default_headers": map[string]string{}}, wantStatus: http.StatusBadRequest},
			{name: "missing base_url", token: tokenA, payload: map[string]any{"id": project1ID, "default_headers": map[string]string{}}, wantStatus: http.StatusBadRequest},
			{name: "missing default_headers", token: tokenA, payload: map[string]any{"id": project1ID, "base_url": "https://example.com"}, wantStatus: http.StatusBadRequest},
			{name: "null default_headers", token: tokenA, payload: map[string]any{"id": project1ID, "base_url": "https://example.com", "default_headers": nil}, wantStatus: http.StatusBadRequest},
			{name: "malformed json", token: tokenA, payload: `{bad`, wantStatus: http.StatusBadRequest},
			{name: "non-owned project", token: tokenB, payload: map[string]any{"id": project1ID, "base_url": "https://evil.example", "default_headers": map[string]string{}}, wantStatus: http.StatusNotFound},
		}

		for _, tc := range negCases {
			t.Run(tc.name, func(t *testing.T) {
				resp, body := doAuthJSON(t, env, http.MethodPatch, "/projects", tc.token, tc.payload)
				if resp.StatusCode != tc.wantStatus {
					t.Fatalf("expected %d, got %d (body=%q)", tc.wantStatus, resp.StatusCode, body)
				}
				if decodeErrorField(t, body) == "" {
					t.Fatalf("expected non-empty error field in %q", body)
				}
			})
		}
	})
}
