package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	maxRequestBodyBytes = 1 << 20
	maxTaskWaitDuration = 30 * time.Second
	defaultTaskWait     = 5 * time.Second
)

type API struct {
	service *Service
	pool    *WorkerPool
}

type createTaskRequest struct {
	Type    TaskType        `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type taskResponse struct {
	ID              int       `json:"id"`
	Type            TaskType  `json:"type"`
	State           TaskState `json:"state"`
	Payload         any       `json:"payload,omitempty"`
	Result          any       `json:"result,omitempty"`
	ProcessingError string    `json:"processing_error,omitempty"`
}

type errorResponse struct {
	Error string `json:"error"`
}

func NewHTTPHandler(service *Service, pool *WorkerPool) (http.Handler, error) {
	if service == nil {
		return nil, errors.New("service cannot be nil")
	}
	if pool == nil {
		return nil, errors.New("worker pool cannot be nil")
	}

	api := &API{service: service, pool: pool}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /tasks", api.createTask)
	mux.HandleFunc("GET /tasks/{id}", api.getTask)
	return mux, nil
}

func (a *API) createTask(w http.ResponseWriter, r *http.Request) {
	if err := r.Context().Err(); err != nil {
		writeAPIError(w, http.StatusRequestTimeout, err.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	var request createTaskRequest
	if err := decodeJSON(r.Body, &request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON request: "+err.Error())
		return
	}

	payload, err := decodePayload(request.Type, request.Payload)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	task, err := a.service.CreateTask(request.Type, payload)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := a.pool.SubmitTaskContext(r.Context(), task.ID); err != nil {
		if deleteErr := a.service.DeleteTask(task.ID); deleteErr != nil {
			writeAPIError(w, http.StatusInternalServerError, fmt.Sprintf(
				"submit task failed: %v; cleanup failed: %v",
				err,
				deleteErr,
			))
			return
		}
		if r.Context().Err() != nil {
			writeAPIError(w, http.StatusRequestTimeout, r.Context().Err().Error())
			return
		}
		writeAPIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}

	created, err := a.service.GetTask(task.ID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, toTaskResponse(created))
}

func (a *API) getTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeAPIError(w, http.StatusBadRequest, "task ID must be a positive integer")
		return
	}

	var task *Task
	if r.URL.Query().Get("wait") == "true" {
		waitDuration, err := parseWaitDuration(r.URL.Query().Get("timeout"))
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), waitDuration)
		defer cancel()
		task, err = a.service.WaitTask(ctx, id)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				writeAPIError(w, http.StatusRequestTimeout, err.Error())
				return
			}
			writeTaskLookupError(w, err)
			return
		}
	} else {
		task, err = a.service.GetTask(id)
		if err != nil {
			writeTaskLookupError(w, err)
			return
		}
	}

	writeJSON(w, http.StatusOK, toTaskResponse(task))
}

func parseWaitDuration(value string) (time.Duration, error) {
	if value == "" {
		return defaultTaskWait, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 || duration > maxTaskWaitDuration {
		return 0, fmt.Errorf("timeout must be a positive duration no greater than %s", maxTaskWaitDuration)
	}
	return duration, nil
}

func decodePayload(taskType TaskType, data json.RawMessage) (any, error) {
	var payload any
	switch taskType {
	case TypeHabit:
		payload = &Habit{}
	case TypeNote:
		payload = &Note{}
	case TypeTodo:
		payload = &Todo{}
	default:
		return nil, fmt.Errorf("unsupported task type: %q", taskType)
	}

	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil, errors.New("payload must be a JSON object")
	}
	if !strings.HasPrefix(trimmed, "{") {
		return nil, errors.New("payload must be a JSON object")
	}
	if err := decodeJSON(strings.NewReader(string(data)), payload); err != nil {
		return nil, fmt.Errorf("invalid %s payload: %w", taskType, err)
	}
	switch value := payload.(type) {
	case *Habit:
		return *value, nil
	case *Note:
		return *value, nil
	case *Todo:
		return *value, nil
	default:
		return nil, errors.New("unsupported payload")
	}
}

func decodeJSON(reader io.Reader, target any) error {
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("request must contain exactly one JSON value")
		}
		return err
	}
	return nil
}

func writeTaskLookupError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrTaskNotFound) {
		writeAPIError(w, http.StatusNotFound, err.Error())
		return
	}
	writeAPIError(w, http.StatusInternalServerError, err.Error())
}

func toTaskResponse(task *Task) taskResponse {
	return taskResponse{
		ID:              task.ID,
		Type:            task.Type,
		State:           task.State,
		Payload:         task.Payload,
		Result:          task.Result,
		ProcessingError: task.ProcessingError,
	}
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Error: message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		return
	}
}
