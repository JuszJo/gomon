package worker

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/JuszJo/api-reliability/internal/database"
	"github.com/jackc/pgx/v5/pgtype"
	bullmq "github.com/taskforcesh/bullmq-go"
)

type MonitorCheckPayload struct {
	database.Monitor
}

var httpClient = &http.Client{
	Timeout: 15 * time.Second,
}

func processOutboxTestCheck(job *bullmq.Job) (any, error) {
	var payload any

	if err := job.DecodeData(&payload); err != nil {
		return nil, bullmq.NewUnrecoverableError("invalid payload: %v", err)
	}

	log.Println(payload)

	return nil, nil
}

func processMonitorCheck(
	ctx context.Context,
	job *bullmq.Job,
	queries *database.Queries,
) (any, error) {
	var payload MonitorCheckPayload

	if err := job.DecodeData(&payload); err != nil {
		return nil, bullmq.NewUnrecoverableError(
			"invalid monitor payload: %v",
			err,
		)
	}

	if payload.ID.String() == "" || payload.Url == "" {
		return nil, bullmq.NewUnrecoverableError(
			"monitor ID and URL are required",
		)
	}

	if payload.Method == "" {
		payload.Method = http.MethodGet
	}

	parsedURL, err := url.ParseRequestURI(payload.Url)
	if err != nil || parsedURL.Host == "" ||
		(parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return nil, bullmq.NewUnrecoverableError(
			"invalid monitor URL",
		)
	}

	query := parsedURL.Query()

	for key, value := range payload.QueryParams {
		query.Set(key, value)
	}

	parsedURL.RawQuery = query.Encode()

	var requestBody io.Reader

	if len(payload.Body) > 0 && string(payload.Body) != "null" {
		requestBody = bytes.NewReader(payload.Body)
	}

	request, err := http.NewRequestWithContext(
		ctx,
		strings.ToUpper(payload.Method),
		parsedURL.String(),
		requestBody,
	)
	if err != nil {
		return nil, bullmq.NewUnrecoverableError("could not create monitor request: %v", err)
	}

	for key, value := range payload.Headers {
		request.Header.Set(key, value)
	}

	startTime := time.Now()

	response, requestErr := httpClient.Do(request)

	result := database.InsertCheckResultParams{
		MonitorID:      payload.ID,
		Success:        false,
		CheckedAt:      pgtype.Timestamptz{Time: time.Now(), Valid: true},
		ResponseTimeMs: pgtype.Int4{Int32: int32(time.Since(startTime).Milliseconds()), Valid: true},
		ErrorMessage:   pgtype.Text{String: "", Valid: true},
	}

	if requestErr != nil {
		result.ErrorMessage = pgtype.Text{String: requestErr.Error(), Valid: true}
	} else {
		defer response.Body.Close()

		_, _ = io.Copy(io.Discard, response.Body)

		result.StatusCode = pgtype.Int4{
			Int32: int32(response.StatusCode),
			Valid: true,
		}

		result.Success = response.StatusCode >= 200 && response.StatusCode < 400
	}

	if err := queries.InsertCheckResult(ctx, result); err != nil {
		return nil, err
	}

	return result, nil
}
