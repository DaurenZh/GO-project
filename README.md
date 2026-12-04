# NotesToDo

## Overview

LifeTrack is a command-line application written in Go for managing habits, notes, and to-do items.

The application demonstrates Go structures, methods, interfaces, pointers, maps, slices, error handling, in-memory storage, and unit testing.

In the SIS specification, a **task** means a unit of work the application processes, not necessarily a to-do-list entry. LifeTrack models a habit, note, or to-do item as input to a task: the application analyzes that input and stores a calculated result. For example, it calculates a habit's completion percentage, counts a note's words and characters, or categorizes a to-do item's priority. The to-do item is one supported domain type; the broader task-processing model is what connects the project to the SIS requirements.

## Features

- Create habit, note, and to-do tasks.
- Validate input before storing tasks.
- Assign a unique ID to every task.
- Store tasks in an in-memory map.
- Retrieve tasks by ID and report errors for missing tasks.
- Process different task types using a shared interface.
- Store processing results in their corresponding tasks.
- Reject unsupported task types, invalid payloads, and invalid state transitions.
- Test application behavior using Go's built-in testing package.
- Update pending tasks after validating the new payload.
- Delete tasks from in-memory storage.
- Reject updates of completed tasks.
- Submit tasks for asynchronous processing by a worker pool.

## Task Types and Processing

### Habit

A habit contains a name, a note, the number of completed days, and the total number of tracked days.

Processing calculates the completion percentage:

`completion percentage = completed days / total days * 100`

### Note

A note contains a title and body.

Processing calculates the word count and Unicode character count (runes) of the body.

### To-do

A to-do item contains a title, body, and priority.

Processing categorizes its priority:
- High: urgent
- Medium: normal
- Low: whenever possible

## Architecture

The application separates its responsibilities across several files:

- `main.go` — demonstrates application usage.
- `models.go` — defines task types, states, domain structures, and validation.
- `processor.go` — defines the `Processor` interface and processing methods.
- `store.go` — stores and retrieves tasks in memory.
- `service.go` — validates, creates, retrieves, and processes tasks.
- `worker_pool.go` — runs the bounded concurrent worker pool.
- `service_test.go` — tests the application's behavior.

The `Processor` interface allows habits, notes, and to-do items to provide their own processing logic through a common method.

The `Store` uses a map keyed by task ID. A `Service` coordinates validation, storage, and processing.

## Concurrent Task Lifecycle

Every new task starts in the `pending` state.

The synchronous lifecycle is:

`Pending → Processing → Completed`

For asynchronous processing, the lifecycle is:

`Pending → Queued → Processing → Completed`

1. **Pending:** The task has been created, validated, and stored, but has not been submitted.
2. **Queued:** The task was accepted by the worker pool and is waiting in its queue.
3. **Processing:** A worker is executing the task's processing method.
4. **Completed:** Processing succeeds, and the result is stored in the task.

If processing fails, the service clears the result, returns the task to `pending`, and records the error in `ProcessingError` so it can be inspected with task retrieval or listing. The task can then be submitted again. Submitting a task that is queued, processing, or completed is rejected.

## Worker Pool

`WorkerPool` starts a fixed number of worker goroutines. The default application uses 3 workers and a buffered queue with capacity 5. Workers receive task IDs through the channel, process tasks independently, and update the synchronized in-memory store.

Submission is non-blocking. If the queue is full, `SubmitTask` returns an error and leaves the task in the `pending` state. Pending and completed tasks may be deleted, but queued and processing tasks cannot be deleted. Once `Stop` is called, new submissions are rejected, the queue is drained, and the method waits for all workers to terminate. Calling `Stop` more than once is safe.

The store protects its map and task state with an `RWMutex`. Workers never hold the store lock while running domain processing; they only lock when claiming a task or storing its result.

## HTTP API

The application listens on `:8080` by default. Set `SIS_HTTP_ADDR` to choose another address.

Create and asynchronously submit a note:

```bash
curl -i -X POST http://localhost:8080/tasks \
  -H 'Content-Type: application/json' \
  -d '{"type":"note","payload":{"title":"Go","body":"Learn Go concurrency"}}'
```

The API responds with `202 Accepted` and a JSON task containing its ID and current state. Supported `type` values are `habit`, `note`, and `todo`; the payload fields correspond to those domain types.

Retrieve the current state and result:

```bash
curl -i http://localhost:8080/tasks/1
```

Wait for processing to finish, with a five-second default wait timeout (maximum 30 seconds):

```bash
curl -i 'http://localhost:8080/tasks/1?wait=true&timeout=10s'
```

The routes are `POST /tasks` and `GET /tasks/{id}`. Invalid JSON or domain input returns `400`, a missing task returns `404`, a full or stopped worker pool returns `503`, and a canceled or expired wait returns `408`. HTTP handlers only validate, create, and submit work; processing remains in the worker pool.

## Context and Graceful Shutdown

Submission uses the HTTP request context only while admitting the task to the pool. Once accepted, the task runs with a worker-pool context and is not canceled just because the HTTP client disconnects. Built-in processors accept a context, and workers record cancellation or processing errors without marking the task completed.

`GET /tasks/{id}?wait=true` waits on task-state notifications using the request context and a configurable timeout. This lets clients cancel waiting without canceling the task itself.

On `SIGINT` or `SIGTERM`, the application first stops worker-pool submissions, then gracefully shuts down the HTTP server and drains accepted tasks. It waits up to 10 seconds; if that deadline expires, the pool cancels its processing context and reports the timeout. The server also uses request read/write and idle timeouts.

## Storage

Tasks are stored in memory using a Go map.

Each task receives an incrementing integer ID when created. Tasks remain available while the application is running, but they are not persisted after the process exits.

## Validation and Error Handling

The application rejects:
- Empty habit names.
- Invalid habit day counts.
- Empty note titles or bodies.
- Empty to-do titles.
- Unsupported to-do priorities.
- Payloads that do not match the specified task type.
- Unsupported task types.
- Attempts to retrieve nonexistent tasks.
- Attempts to process tasks in an invalid state.

Errors are returned to the caller rather than silently ignored.

## Requirements

- Go 1.27 or later.

## Building and Running

Build and run the HTTP server:

```bash
go build ./...
go run .
```

The server address can be overridden:

```bash
SIS_HTTP_ADDR=127.0.0.1:8081 go run .
```

## Running Tests

Run all tests:

```bash
go test ./...
```

Display each test:

```bash
go test -v ./...
```

Run static analysis:

```bash
go vet ./...
```

Check formatting:

```bash
gofmt -l .
```

Run the race detector:

```bash
go test -race ./...
```

The test suite covers task creation, invalid input, retrieval, missing-task errors, processing, result correctness, lifecycle states, invalid operations, multiple independent tasks, worker submission, shutdown, concurrent access, HTTP status and response behavior, cancellation, timeouts, and graceful shutdown.