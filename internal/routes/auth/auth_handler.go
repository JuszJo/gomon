package auth

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/JuszJo/api-reliability/internal/middleware"
	"github.com/JuszJo/api-reliability/internal/response"
	"github.com/JuszJo/api-reliability/internal/token"
	"github.com/JuszJo/api-reliability/internal/validation"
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
		response.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	body.normalize()
	if body.FirstName == "" || body.LastName == "" || body.Email == "" || len(body.Password) < 8 {
		response.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "first_name, last_name, email, and password (min 8 chars) are required"})
		return
	}

	if !validation.IsValidEmail(body.Email) {
		response.WriteJSONError(w, http.StatusBadRequest, "invalid email")
		return
	}

	hashBytes, err := bcrypt.GenerateFromPassword([]byte(body.Password), bcrypt.DefaultCost)
	if err != nil {
		response.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to hash password"})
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
			response.WriteJSON(w, http.StatusConflict, map[string]string{"error": "email already exists"})
			return
		}
		log.Println(err)
		response.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create user"})
		return
	}

	// response.WriteJSON(w, http.StatusCreated, map[string]any{"message": "successful", "data": toUserResponse(user)})
	response.WriteJSON(w, http.StatusCreated, response.DataResponse{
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
		response.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	email := strings.TrimSpace(strings.ToLower(body.Email))
	if email == "" || body.Password == "" {
		response.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "email and password are required"})
		return
	}

	if !validation.IsValidEmail(email) {
		response.WriteJSONError(w, http.StatusBadRequest, "invalid email")
		return
	}

	user, err := r_ctx.queries.GetUserByEmail(r.Context(), email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			response.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
			return
		}
		log.Println(err)
		response.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to fetch user"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(body.Password)); err != nil {
		response.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}

	userIDStr := user.ID.String()
	token, err := token.CreateToken(r_ctx.jwtSecret, userIDStr, user.Role, r_ctx.tokenTTL)
	if err != nil {
		response.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to generate token"})
		return
	}

	response.WriteJSON(w, http.StatusOK, response.DataResponse{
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
		response.WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	userID, err := uuid.Parse(claims.UserID)
	if err != nil {
		response.WriteJSONError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	user, err := r_ctx.queries.GetUserByID(r.Context(), userID)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			response.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "User not found"})
			return
		}
		log.Println(err)
		response.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to fetch user"})
		return
	}

	response.WriteJSON(w, http.StatusOK, response.DataResponse{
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
