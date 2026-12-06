package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/middleware"
	response "github.com/JuszJo/api-reliability/internal/response"
	"github.com/JuszJo/api-reliability/internal/token"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/crypto/bcrypt"
)

type routeContext struct {
	queries   *database.Queries
	jwtSecret string
	tokenTTL  time.Duration
}

func NewRouteContext(queries *database.Queries, jwtSecret string, tokenTTL time.Duration) *routeContext {
	return &routeContext{
		queries:   queries,
		jwtSecret: jwtSecret,
		tokenTTL:  tokenTTL,
	}
}

type signupRequestBody struct {
	FirstName string  `json:"first_name"`
	LastName  string  `json:"last_name"`
	Email     string  `json:"email"`
	Password  string  `json:"password"`
	Country   *string `json:"country"`
}

type loginRequestBody struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func ptrToPgText(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{Valid: false}
	}
	return pgtype.Text{String: *s, Valid: true}
}

// func pgTextToPtr(t pgtype.Text) *string {
// 	if !t.Valid {
// 		return nil
// 	}
// 	val := t.String
// 	return &val
// }

func (r *signupRequestBody) normalize() {
	r.FirstName = strings.TrimSpace(r.FirstName)
	r.LastName = strings.TrimSpace(r.LastName)
	r.Email = strings.TrimSpace(strings.ToLower(r.Email))
	if r.Country != nil {
		trimmed := strings.TrimSpace(*r.Country)
		if trimmed == "" {
			r.Country = nil
		} else {
			r.Country = &trimmed
		}
	}
}

func (r_ctx *routeContext) Signup(w http.ResponseWriter, r *http.Request) {
	var body signupRequestBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	body.normalize()
	if body.FirstName == "" || body.LastName == "" || body.Email == "" || len(body.Password) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "first_name, last_name, email, and password (min 8 chars) are required"})
		return
	}

	hashBytes, err := bcrypt.GenerateFromPassword([]byte(body.Password), bcrypt.DefaultCost)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to hash password"})
		return
	}

	user, err := r_ctx.queries.CreateUser(r.Context(), database.CreateUserParams{
		FirstName:    body.FirstName,
		LastName:     body.LastName,
		Email:        body.Email,
		PasswordHash: string(hashBytes),
		Country:      ptrToPgText(body.Country),
	})

	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "email already exists"})
			return
		}
		fmt.Println(err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create user"})
		return
	}

	// writeJSON(w, http.StatusCreated, map[string]any{"message": "successful", "data": toUserResponse(user)})
	writeJSON(w, http.StatusCreated, response.DataResponse{
		Message: "success",
		Data: map[string]any{
			"id":         user.ID,
			"first_name": user.FirstName,
			"last_name":  user.LastName,
			"email":      user.Email,
			"role":       user.Role,
			"country":    user.Country,
			"created_at": user.CreatedAt,
		},
	})
}

func (r_ctx *routeContext) Login(w http.ResponseWriter, r *http.Request) {
	var body loginRequestBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	email := strings.TrimSpace(strings.ToLower(body.Email))
	if email == "" || body.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "email and password are required"})
		return
	}

	user, err := r_ctx.queries.GetUserByEmail(r.Context(), email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
			return
		}
		fmt.Println(err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to fetch user"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(body.Password)); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}

	userIDStr := user.ID.String()
	token, err := token.CreateToken(r_ctx.jwtSecret, userIDStr, user.Role, r_ctx.tokenTTL)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to generate token"})
		return
	}

	writeJSON(w, http.StatusOK, response.DataResponse{
		Message: "success",
		Data: map[string]any{
			"token": token,
			"user": map[string]any{
				"id":         user.ID,
				"first_name": user.FirstName,
				"last_name":  user.LastName,
				"email":      user.Email,
				"role":       user.Role,
				"country":    user.Country,
				"created_at": user.CreatedAt,
			},
		},
	})
}

func (r_ctx *routeContext) GetProfile(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	userID, err := uuid.Parse(claims.UserID)
	if err != nil {
		http.Error(w, "invalid user id", http.StatusBadRequest)
		return
	}

	user, err := r_ctx.queries.GetUserByID(r.Context(), userID)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "User not found"})
			return
		}
		fmt.Println(err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to fetch user"})
		return
	}

	writeJSON(w, http.StatusOK, response.DataResponse{
		Message: "success",
		Data: map[string]any{
			"id":         user.ID,
			"first_name": user.FirstName,
			"last_name":  user.LastName,
			"email":      user.Email,
			"role":       user.Role,
			"country":    user.Country,
			"created_at": user.CreatedAt,
		}})
}

func (r_ctx *routeContext) GetIP(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"message": "success"})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
