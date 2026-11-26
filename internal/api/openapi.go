package api

import "net/http"

func op(summary string, body bool, codes ...string) map[string]any {
	resp := map[string]any{}
	for _, c := range codes {
		resp[c] = map[string]any{"description": map[string]string{"200": "OK", "201": "Created", "202": "Accepted / still running", "400": "Malformed JSON",
			"401": "Unauthorized", "404": "Not found", "409": "Invalid state transition", "415": "Content-Type must be application/json",
			"422": "Validation failed"}[c], "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/" + schemaFor(c)}}}}
	}
	o := map[string]any{"summary": summary, "responses": resp}
	if body {
		o["requestBody"] = map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/TaskRequest"}}}}
	}
	return o
}

func schemaFor(code string) string {
	if code[0] == '2' {
		return "Any"
	}
	return "Error"
}

func idParam() []any {
	return []any{map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}}
}

func withParams(o map[string]any, p []any) map[string]any { o["parameters"] = p; return o }

func (s *Server) openapi(w http.ResponseWriter, r *http.Request) {
	spec := map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]any{"title": "APEX Agent API", "version": Version, "description": "Local autonomous agent API. All errors use {\"error\":{\"code\",\"message\"}}."},
		"servers": []any{map[string]string{"url": "http://127.0.0.1:7070"}},
		"components": map[string]any{
			"securitySchemes": map[string]any{"bearer": map[string]string{"type": "http", "scheme": "bearer", "description": "Required only when APEX_API_TOKEN is set"}},
			"schemas": map[string]any{
				"Any": map[string]string{"type": "object"},
				"Error": map[string]any{"type": "object", "properties": map[string]any{"error": map[string]any{"type": "object",
					"properties": map[string]any{"code": map[string]string{"type": "string"}, "message": map[string]string{"type": "string"}}}}},
				"Task": map[string]any{"type": "object", "description": "Task view returned by /tasks and /tasks/{id}", "properties": map[string]any{
					"id": map[string]string{"type": "string"}, "goal": map[string]string{"type": "string"}, "lang": map[string]string{"type": "string"},
					"intent": map[string]string{"type": "string"},
					"state":  map[string]any{"type": "string", "enum": []string{"queued", "running", "paused", "resuming", "completed", "failed", "cancelled"}},
					"display_state": map[string]any{"type": "string", "enum": []string{"queued", "running", "waiting", "retrying", "paused", "resuming", "completed", "failed", "cancelled"},
						"description": "state refined for display: waiting = blocked on a model call or queued; retrying = backing off before a retry"},
					"activity": map[string]any{"type": "object", "description": "present while running", "properties": map[string]any{
						"phase": map[string]any{"type": "string", "enum": []string{"running", "waiting", "retrying"}}, "stage": map[string]string{"type": "string"},
						"tool": map[string]string{"type": "string"}, "provider": map[string]string{"type": "string"}, "model": map[string]string{"type": "string"},
						"attempt": map[string]string{"type": "integer"}, "detail": map[string]string{"type": "string"}, "since": map[string]string{"type": "string", "format": "date-time"}}},
					"state_reason": map[string]string{"type": "string"}, "result": map[string]string{"type": "string", "description": "Markdown answer"},
					"result_meta": map[string]string{"type": "object"}, "checkpoint": map[string]string{"type": "object"},
					"heartbeat_at": map[string]string{"type": "string", "format": "date-time"}, "deadline_at": map[string]string{"type": "string", "format": "date-time"},
				}},
				"TaskRequest": map[string]any{"type": "object", "properties": map[string]any{
					"message":   map[string]string{"type": "string", "description": "Natural-language request (Arabic or English), max 100000 chars"},
					"goal":      map[string]string{"type": "string", "description": "Alias of message"},
					"lang":      map[string]any{"type": "string", "enum": []string{"ar", "en", "auto"}},
					"wait":      map[string]string{"type": "boolean", "description": "chat only: wait for completion (default true)"},
					"timeout_s": map[string]any{"type": "integer", "minimum": 0, "maximum": 900},
				}},
			},
		},
		"security": []any{map[string]any{"bearer": []string{}}},
		"paths": map[string]any{
			"/api/v1/chat":                map[string]any{"post": op("Submit a message and (by default) wait for the answer", true, "200", "202", "400", "422")},
			"/api/v1/tasks":               map[string]any{"post": op("Create an asynchronous task", true, "201", "400", "422"), "get": op("List tasks (?state=a,b&limit=n)", false, "200", "422")},
			"/api/v1/tasks/{id}":          map[string]any{"get": withParams(op("Task with steps and observations", false, "200", "404"), idParam())},
			"/api/v1/tasks/{id}/pause":    map[string]any{"post": withParams(op("Pause at the next safe step boundary", false, "200", "404", "409"), idParam())},
			"/api/v1/tasks/{id}/resume":   map[string]any{"post": withParams(op("Resume a paused task", false, "200", "404", "409"), idParam())},
			"/api/v1/tasks/{id}/cancel":   map[string]any{"post": withParams(op("Cancel a task", false, "200", "404", "409"), idParam())},
			"/api/v1/tasks/{id}/approve":  map[string]any{"post": withParams(op("Approve the step awaiting approval", false, "200", "404", "409"), idParam())},
			"/api/v1/tasks/{id}/reject":   map[string]any{"post": withParams(op("Reject the step awaiting approval", false, "200", "404", "409"), idParam())},
			"/api/v1/stop":                map[string]any{"post": op("Global emergency stop", false, "200")},
			"/api/v1/start":               map[string]any{"post": op("Release the global stop", false, "200")},
			"/api/v1/providers":           map[string]any{"get": op("Provider health, circuits and history (no secrets)", false, "200")},
			"/api/v1/health":              map[string]any{"get": op("Service, database, browser, sandbox health", false, "200")},
			"/api/v1/metrics":             map[string]any{"get": op("Latency p50/p95/p99 (core + browser)", false, "200")},
			"/api/v1/tools":               map[string]any{"get": op("Tool registry with input schemas and permission levels", false, "200")},
			"/api/v1/qureo/doctrine":      map[string]any{"get": op("The unified QUREO instruction set the agent follows, each rule with its origin (?lang=ar|en)", false, "200")},
			"/api/v1/qureo/session":       map[string]any{"get": op("Continuous QUREO session: live step, counters, completed and failed exercises, blocked reason", false, "200")},
			"/api/v1/learning":            map[string]any{"get": op("Learning Studio state: recording demonstration, last observed operation, skills (status, version, decayed confidence, successes/failures), demonstrations, supervisor corrections, site layout knowledge; ?memory=1 adds the full skill memory", false, "200", "503"), "post": op("Supervisor operation on learned behavior: {op: demo_start|demo_stop|note|correct|propose|verify|approve|reject|delete|edit|rollback|run|explain, ...}; audited; credentials, tests/exams and answers are never learned; approvals stay enforced", false, "200", "404", "409", "422")},
			"/api/v1/browser/tool":        map[string]any{"post": op("Operator browser access through APEX (which holds the controller lease): {tool, args} for browser.nav/navigate/observe/history/tabs/links/extract/screenshot/visual and editor detect/read; audited; approval-gated actions return 409", false, "200", "403", "409", "422")},
			"/api/v1/browser/navigation":  map[string]any{"get": op("Adaptive navigation engine state: page, page kind, scroll container and position, strategy, target, failed interactions, recovery, last verified transition, recent attempts", false, "200", "503")},
			"/api/v1/browser/activity":    map[string]any{"get": op("The browser interactions actually performed, newest first: action, target, strategy, result, navigation", false, "200", "503")},
			"/api/v1/qureo/session/start": map[string]any{"post": op("Start continuous QUREO solving (bounded retries, duration and cycle pause are configurable)", true, "200", "400", "503")},
			"/api/v1/qureo/session/stop":  map[string]any{"post": op("Stop the running continuous QUREO session at the next safe point", true, "200", "404")},
			"/api/v1/memory/search":       map[string]any{"get": op("Full-text memory search (?q=&limit=)", false, "200", "422")},
			"/api/v1/memory/solutions":    map[string]any{"get": op("List stored solutions", false, "200")},
			"/api/v1/memory/solutions/{id}": map[string]any{"get": withParams(op("Get solution", false, "200", "404"), idParam()),
				"patch":  withParams(op("Correct a solution: {notes, invalidated, reusable}", false, "200", "404", "422"), idParam()),
				"delete": withParams(op("Delete a solution", false, "200", "404"), idParam())},
			"/api/v1/memory/knowledge/{id}": map[string]any{"get": withParams(op("Research summary with sources", false, "200", "404"), idParam()),
				"delete": withParams(op("Delete research summary", false, "200", "404"), idParam())},
			"/api/v1/memory/learning": map[string]any{"get": op("Self-reported learning progress", false, "200"), "put": op("Upsert {topic, level, notes}", false, "200", "422")},
			"/api/v1/browser":         map[string]any{"get": op("Browser status", false, "200")},
			"/api/v1/audit":           map[string]any{"get": op("Audit log", false, "200")},
			"/api/v1/tool-executions": map[string]any{"get": op("Tool execution history (?task_id=)", false, "200")},
			"/api/v1/events":          map[string]any{"get": op("WebSocket stream of live events (task.state, task.activity, step.updated, observation, tool.*, global.*)", false, "200")},
			"/api/v1/pause":           map[string]any{"post": op("Global pause: running tasks stop at the next safe step boundary; new work waits", false, "200")},
			"/api/v1/resume":          map[string]any{"post": op("Release a global pause or resource hold", false, "200")},
			"/api/v1/providers/{name}/enable": map[string]any{"post": withParams(op("Enable a provider for routing", false, "200", "404"),
				[]any{map[string]any{"name": "name", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}})},
			"/api/v1/providers/{name}/disable": map[string]any{"post": withParams(op("Disable a provider (not routed to until enabled)", false, "200", "404"),
				[]any{map[string]any{"name": "name", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}})},
			"/api/v1/browser/disconnect":      map[string]any{"post": op("Detach from the browser (CDP mode leaves the user's browser running)", false, "200")},
			"/api/v1/browser/reconnect":       map[string]any{"post": op("Re-attach / relaunch the browser", false, "200")},
			"/api/v1/insights":                map[string]any{"get": op("Learning insights: failure classes, recovery outcomes, provider success by task type", false, "200")},
			"/api/v1/resources":               map[string]any{"get": op("Resource usage: disk, database size, memory, goroutines, CPU, queue, browser processes", false, "200")},
			"/api/v1/workspace/rollback/{id}": map[string]any{"post": withParams(op("Roll back an applied workspace change set (restores files from its backup; 409 if a file was edited after the apply)", false, "200", "409", "422"), idParam())},
			"/api/v1/openapi.json":            map[string]any{"get": op("This document", false, "200")},
		},
	}
	writeJSON(w, 200, spec)
}
