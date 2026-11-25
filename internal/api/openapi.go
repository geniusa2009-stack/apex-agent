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
			"/api/v1/chat":               map[string]any{"post": op("Submit a message and (by default) wait for the answer", true, "200", "202", "400", "422")},
			"/api/v1/tasks":              map[string]any{"post": op("Create an asynchronous task", true, "201", "400", "422"), "get": op("List tasks (?state=a,b&limit=n)", false, "200", "422")},
			"/api/v1/tasks/{id}":         map[string]any{"get": withParams(op("Task with steps and observations", false, "200", "404"), idParam())},
			"/api/v1/tasks/{id}/pause":   map[string]any{"post": withParams(op("Pause at the next safe step boundary", false, "200", "404", "409"), idParam())},
			"/api/v1/tasks/{id}/resume":  map[string]any{"post": withParams(op("Resume a paused task", false, "200", "404", "409"), idParam())},
			"/api/v1/tasks/{id}/cancel":  map[string]any{"post": withParams(op("Cancel a task", false, "200", "404", "409"), idParam())},
			"/api/v1/tasks/{id}/approve": map[string]any{"post": withParams(op("Approve the step awaiting approval", false, "200", "404", "409"), idParam())},
			"/api/v1/tasks/{id}/reject":  map[string]any{"post": withParams(op("Reject the step awaiting approval", false, "200", "404", "409"), idParam())},
			"/api/v1/stop":               map[string]any{"post": op("Global emergency stop", false, "200")},
			"/api/v1/start":              map[string]any{"post": op("Release the global stop", false, "200")},
			"/api/v1/providers":          map[string]any{"get": op("Provider health, circuits and history (no secrets)", false, "200")},
			"/api/v1/health":             map[string]any{"get": op("Service, database, browser, sandbox health", false, "200")},
			"/api/v1/metrics":            map[string]any{"get": op("Latency p50/p95/p99 (core + browser)", false, "200")},
			"/api/v1/tools":              map[string]any{"get": op("Tool registry with input schemas and permission levels", false, "200")},
			"/api/v1/memory/search":      map[string]any{"get": op("Full-text memory search (?q=&limit=)", false, "200", "422")},
			"/api/v1/memory/solutions":   map[string]any{"get": op("List stored solutions", false, "200")},
			"/api/v1/memory/solutions/{id}": map[string]any{"get": withParams(op("Get solution", false, "200", "404"), idParam()),
				"patch":  withParams(op("Correct a solution: {notes, invalidated, reusable}", false, "200", "404", "422"), idParam()),
				"delete": withParams(op("Delete a solution", false, "200", "404"), idParam())},
			"/api/v1/memory/knowledge/{id}": map[string]any{"get": withParams(op("Research summary with sources", false, "200", "404"), idParam()),
				"delete": withParams(op("Delete research summary", false, "200", "404"), idParam())},
			"/api/v1/memory/learning": map[string]any{"get": op("Self-reported learning progress", false, "200"), "put": op("Upsert {topic, level, notes}", false, "200", "422")},
			"/api/v1/browser":         map[string]any{"get": op("Browser status", false, "200")},
			"/api/v1/audit":           map[string]any{"get": op("Audit log", false, "200")},
			"/api/v1/tool-executions": map[string]any{"get": op("Tool execution history (?task_id=)", false, "200")},
			"/api/v1/events":          map[string]any{"get": op("WebSocket stream of live events (task.state, step.updated, observation, tool.*)", false, "200")},
		},
	}
	writeJSON(w, 200, spec)
}
