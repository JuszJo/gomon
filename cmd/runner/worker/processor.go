package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	bullmq "github.com/taskforcesh/bullmq-go"
)

type MonitorCheckPayload struct {
	MonitorID   string            `json:"monitor_id"`
	URL         string            `json:"url"`
	Method      string            `json:"method"`
	Headers     map[string]string `json:"headers"`
	QueryParams map[string]string `json:"query_params"`
	Body        json.RawMessage   `json:"body"`
}

type MonitorCheckResult struct {
	MonitorID  string        `json:"monitor_id"`
	StatusCode int           `json:"status_code"`
	Duration   time.Duration `json:"duration"`
	Successful bool          `json:"successful"`
}

var httpClient = &http.Client{
	Timeout: 15 * time.Second,
}

func processOutboxTestCheck(ctx context.Context, job *bullmq.Job) (any, error) {
	var payload any

	if err := job.DecodeData(&payload); err != nil {
		return nil, bullmq.NewUnrecoverableError(
			"invalid payload: %v",
			err,
		)
	}

	log.Println(payload)

	return nil, nil
}

func processMonitorCheck(
	ctx context.Context,
	job *bullmq.Job,
) (any, error) {
	var payload MonitorCheckPayload

	if err := job.DecodeData(&payload); err != nil {
		return nil, bullmq.NewUnrecoverableError(
			"invalid monitor payload: %v",
			err,
		)
	}

	if payload.MonitorID == "" || payload.URL == "" {
		return nil, bullmq.NewUnrecoverableError(
			"monitor ID and URL are required",
		)
	}

	if payload.Method == "" {
		payload.Method = http.MethodGet
	}

	parsedURL, err := url.ParseRequestURI(payload.URL)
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

	if len(payload.Body) > 0 &&
		string(payload.Body) != "null" {
		requestBody = bytes.NewReader(payload.Body)
	}

	request, err := http.NewRequestWithContext(
		ctx,
		strings.ToUpper(payload.Method),
		parsedURL.String(),
		requestBody,
	)
	if err != nil {
		return nil, bullmq.NewUnrecoverableError(
			"could not create monitor request: %v",
			err,
		)
	}

	for key, value := range payload.Headers {
		request.Header.Set(key, value)
	}

	startTime := time.Now()

	response, err := httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf(
			"monitor %s request failed: %w",
			payload.MonitorID,
			err,
		)
	}
	defer response.Body.Close()

	_, _ = io.Copy(io.Discard, response.Body)

	result := MonitorCheckResult{
		MonitorID:  payload.MonitorID,
		StatusCode: response.StatusCode,
		Duration:   time.Since(startTime),
		Successful: response.StatusCode >= 200 &&
			response.StatusCode < 400,
	}

	// TODO: Persist result

	return result, nil
}
