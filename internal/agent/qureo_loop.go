package agent

// Continuous QUREO mode: a supervised session that keeps solving the exercises it finds, across exercises and
// lessons, until it is stopped, nothing unfinished is reachable, or a real blocker stops it. It reuses the same
// browser controller and the same QUREO tools as a single exercise; it never opens a second browser and never
// records anything the platform did not show.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/apex-agent/apex/internal/qureo"
	"github.com/apex-agent/apex/internal/tools"
)

// nextLessonRe matches the platform's own link to the following lesson.
var nextLessonRe = regexp.MustCompile(`(?i)(الانتقال إلى الدرس التالي|الدرس التالي|الانتقال إلى المراجعة|مراجعة الفصل|الانتقال إلى الفصل التالي|العودة إلى قائمة الفصول|قائمة الفصول|next lesson|次のレッスン)`)

// forwardLinkPattern narrows link discovery to the page's own forward controls before they are read in full.
const forwardLinkPattern = `الانتقال إلى|الدرس التالي|مراجعة|الفصل التالي|قائمة الفصول|next`

// lessonCardRe matches a control that names a numbered lesson or chapter, which is how a course page lists its path.
var lessonCardRe = regexp.MustCompile(`^\s*\d+\s*\S|^\s*(الدرس|الفصل|الوحدة)\s`)

// QureoLoop owns the running session (at most one at a time).
type QureoLoop struct {
	mu sync.Mutex
	// triedCards remembers which course-page cards this session has already opened, so a walk down a lesson list
	// never loops over the same card.
	triedCards map[string]bool
	sess       *qureo.Session
	store      *qureo.SessionStore
	cancel     context.CancelFunc
	done       chan struct{}
}

// QureoSessionView returns the current (or last) session snapshot.
func (a *Agent) QureoSessionView() *qureo.Session {
	if a.qureoLoop == nil {
		return nil
	}
	a.qureoLoop.mu.Lock()
	defer a.qureoLoop.mu.Unlock()
	if a.qureoLoop.sess == nil {
		return nil
	}
	s := *a.qureoLoop.sess
	return &s
}

// StartQureoSession begins continuous solving. It refuses while another session is running.
func (a *Agent) StartQureoSession(limits qureo.Limits) (*qureo.Session, error) {
	if a.qureoLoop == nil {
		return nil, errors.New("continuous QUREO mode is not configured")
	}
	l := a.qureoLoop
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sess != nil && l.sess.State == qureo.SessionRunning {
		cp := *l.sess
		return &cp, nil
	}
	sess := qureo.NewSession(limits)
	ctx, cancel := context.WithCancel(a.baseCtx)
	l.sess, l.cancel, l.done = sess, cancel, make(chan struct{})
	a.saveQureoSession(sess)
	a.publish("qureo.session", "", a.qureoSessionData(sess))
	go a.runQureoSession(ctx, sess, l.done)
	cp := *sess
	return &cp, nil
}

// StopQureoSession stops the running session at the next safe point.
func (a *Agent) StopQureoSession(reason string) *qureo.Session {
	if a.qureoLoop == nil {
		return nil
	}
	l := a.qureoLoop
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sess == nil {
		return nil
	}
	if reason == "" {
		reason = "stopped by the user"
	}
	l.sess.Finish(qureo.SessionStopped, reason)
	if l.cancel != nil {
		l.cancel()
	}
	a.saveQureoSession(l.sess)
	a.publish("qureo.session", "", a.qureoSessionData(l.sess))
	cp := *l.sess
	return &cp
}

func (a *Agent) saveQureoSession(s *qureo.Session) {
	if a.qureoLoop == nil {
		return
	}
	if err := a.qureoLoop.store.Save(s); err != nil {
		a.log.Warn("save qureo session", "err", err)
	}
}

func (a *Agent) qureoSessionData(s *qureo.Session) map[string]any {
	return map[string]any{"id": s.ID, "state": s.State, "step": s.Step, "url": s.CurrentURL, "lesson": s.Lesson,
		"exercise": s.Exercise, "attempted": s.Attempted, "solved": s.Solved, "failed": s.Failed, "skipped": s.Skipped,
		"cycles": s.Cycles, "duration_ms": s.DurationMS, "blocked": s.Blocked, "stop_reason": s.StopReason,
		"last_success": s.LastSuccess}
}

// setStep records the step the session is on and publishes it.
func (a *Agent) qureoSetStep(s *qureo.Session, step string) {
	l := a.qureoLoop
	l.mu.Lock()
	s.Step = step
	s.Touch()
	a.saveQureoSession(s)
	// Snapshot while the lock is held: the session is written concurrently by the worker.
	data := a.qureoSessionData(s)
	l.mu.Unlock()
	a.publish("qureo.session", "", data)
}

// call runs one QUREO tool inside the session and returns its output.
func (a *Agent) qureoCall(ctx context.Context, s *qureo.Session, name string, args map[string]any) (map[string]any, error) {
	out, err := a.tools.Execute(ctx, name, &tools.Call{TaskID: "qureo-session:" + s.ID, Args: args, Approved: testAccountToolApproval(s, name)})
	if err != nil {
		return out, err
	}
	return out, nil
}

// sessionResult is the outcome of solving one exercise inside a session.
type sessionResult struct {
	outcome qureo.Outcome
	err     error
	blocked string
}

// runQureoSession is the continuous loop.
func (a *Agent) runQureoSession(ctx context.Context, s *qureo.Session, done chan struct{}) {
	defer close(done)
	deadline := time.Now().Add(time.Duration(s.Limits.MaxDurationSec) * time.Second)
	for {
		if ctx.Err() != nil {
			a.qureoFinish(s, qureo.SessionStopped, "stopped")
			return
		}
		if time.Now().After(deadline) {
			a.qureoFinish(s, qureo.SessionStopped, fmt.Sprintf("reached the session duration limit (%ds)", s.Limits.MaxDurationSec))
			return
		}
		l := a.qureoLoop
		l.mu.Lock()
		cycles := s.Cycles
		l.mu.Unlock()
		_ = cycles

		pg, err := a.qureoObservePage(ctx, s)
		if err != nil {
			if ctx.Err() != nil {
				a.qureoFinish(s, qureo.SessionStopped, "stopped")
				return
			}
			if a.qureoRecover(ctx, err) {
				continue
			}
			a.qureoFinish(s, qureo.SessionBlocked, "cannot observe the QUREO page: "+err.Error())
			return
		}
		url := fmt.Sprint(pg["url"])
		editors, _ := pg["editors"].([]any)
		l.mu.Lock()
		s.Cycles++
		s.CurrentURL = url
		s.Touch()
		// Snapshot while the lock is held: the session is written concurrently by the worker.
		data := a.qureoSessionData(s)
		l.mu.Unlock()
		a.publish("qureo.session", "", data)

		// Result pages are terminal for this attempt. Never interpret a retake as Start.
		if strings.Contains(url, "/test/result") || strings.Contains(url, "/review/result") {
			if a.qureoAdvance(ctx, s) {
				continue
			}
			a.qureoFinish(s, qureo.SessionCompleted, "platform result reached; no permitted forward control; never resetting or retaking")
			return
		}
		// A test page looks like an exercise page — it even has an editor — but its questions are answered as an
		// assessment, never as ordinary exercises, or the two would fight over the same screen. A numbered question on
		// the page settles it without racing the render.
		if qureo.PageIsAssessment(fmt.Sprint(pg["text"])) || a.qureoInAssessment(ctx, s) || (s.Limits.TestAccount && qureo.AssessmentNextReason(controlNames(pg)) != "") {
			if a.qureoTakeAssessment(ctx, s) {
				continue
			}
		}
		// A tool may navigate successfully before the destination finishes rendering.
		// Never fall back to an editor snapshot from the previous page.
		if fresh, err := a.qureoCall(ctx, s, "browser.observe", map[string]any{"mode": "compact"}); err == nil {
			if current := fmt.Sprint(asAnyMap(fresh["page"])["url"]); current != "" && current != "<nil>" && current != url {
				continue
			}
		}
		if len(editors) == 0 {
			// A screen that waits behind a checkbox is settled first: the box is ticked through a real click, its state
			// verified, and the button it unblocks pressed. A box the platform disabled is reported, never forced.
			if a.qureoCompleteGate(ctx, s) {
				continue
			}
			// Why this page cannot be worked comes first: a lock, the learner's own confirmation, or a graded test is a
			// reason to report, not a reason to wander off looking for another page.
			if a.qureoTakeAssessment(ctx, s) {
				continue
			}
			if reason := qureoLearnerGate(pg); reason != "" {
				a.qureoFinish(s, qureo.SessionBlocked, reason)
				return
			}
			if a.qureoAdvance(ctx, s) {
				continue
			}
			a.qureoFinish(s, qureo.SessionCompleted, "no exercise is visible on this page and no next lesson is reachable")
			return
		}
		idx := a.qureoNextEditableExercise(s, url, editors)
		if idx < 0 {
			if a.qureoCompleteGate(ctx, s) {
				continue
			}
			if reason := qureoLearnerGate(pg); reason != "" {
				a.qureoFinish(s, qureo.SessionBlocked, reason)
				return
			}
			if a.qureoTakeAssessment(ctx, s) {
				continue
			}
			if a.qureoAdvance(ctx, s) {
				continue
			}
			a.qureoFinish(s, qureo.SessionCompleted, "every exercise on this page is finished or out of attempts, and no next lesson is reachable")
			return
		}
		res := a.qureoSolveOne(ctx, s, url, idx)
		switch {
		case res.err != nil && ctx.Err() != nil:
			a.qureoFinish(s, qureo.SessionStopped, "stopped")
			return
		case res.err != nil:
			if a.qureoRecover(ctx, res.err) {
				continue
			}
			a.qureoFinish(s, qureo.SessionBlocked, fmt.Sprintf("exercise %d on %s could not be attempted: %v", idx, url, res.err))
			return
		}
		l.mu.Lock()
		// Any handled exercise (solved, failed or skipped) is progress; only unbroken failure cycles are a stall.
		a.qureoStalls = 0
		pause := time.Duration(s.Limits.CyclePauseMS) * time.Millisecond
		l.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// qureoFinish ends the session and persists it.
func (a *Agent) qureoFinish(s *qureo.Session, state, reason string) {
	l := a.qureoLoop
	l.mu.Lock()
	s.Finish(state, reason)
	a.saveQureoSession(s)
	// Snapshot while the lock is held: the session is written concurrently by the worker.
	data := a.qureoSessionData(s)
	l.mu.Unlock()
	a.publish("qureo.session", "", data)
}

// qureoRecover reconnects the browser after a recoverable connection failure.
func (a *Agent) qureoRecover(ctx context.Context, err error) bool {
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "connect") && !strings.Contains(msg, "disconnected") && !strings.Contains(msg, "closed") && !strings.Contains(msg, "econnrefused") {
		return false
	}
	if a.browser == nil {
		return false
	}
	if _, rerr := a.browser.Do(ctx, "/v1/control", map[string]any{"op": "reconnect"}); rerr != nil {
		a.log.Warn("qureo session: browser reconnect failed", "err", rerr)
		return false
	}
	time.Sleep(time.Second)
	return true
}

// qureoNextExercise returns the position of the first exercise on this page that still has attempts left, or -1.
func (a *Agent) qureoNextExercise(s *qureo.Session, url string, editors int) int {
	l := a.qureoLoop
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := 0; i < editors; i++ {
		key := qureo.Key(url, i)
		if s.IsCompleted(key) || s.Exhausted(key) {
			continue
		}
		return i
	}
	return -1
}

// asAnySlice and asAnyMap read decoded JSON without repeating the type assertions everywhere.
func asAnySlice(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}

func asAnyMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// controlNames lists the visible control labels a page reports.
func controlNames(page map[string]any) []string {
	ctrls, _ := page["controls"].([]any)
	names := make([]string, 0, len(ctrls))
	for _, raw := range ctrls {
		c, _ := raw.(map[string]any)
		names = append(names, fmt.Sprint(c["name"]))
	}
	return names
}

// qureoLearnerGate reports the lesson's own comprehension check when the page shows one, so a session that cannot go
// on says why instead of calling the page finished.
func qureoLearnerGate(page map[string]any) string {
	ctrls, _ := page["controls"].([]any)
	names := make([]string, 0, len(ctrls))
	for _, raw := range ctrls {
		c, _ := raw.(map[string]any)
		names = append(names, fmt.Sprint(c["name"]))
	}
	text := fmt.Sprint(page["text"])
	if reason := qureo.LearnerGateReason(text, names); reason != "" {
		return reason
	}
	if reason := qureo.LockedContentReason(text); reason != "" {
		return reason
	}
	return qureo.AssessmentNextReason(names)
}

// qureoObservePage reads the page, and when it shows no exercise editor it first walks the page so a lazily mounted
// lesson renders its sections, then reads again. A page that is really empty still reads as empty.
func (a *Agent) qureoObservePage(ctx context.Context, s *qureo.Session) (map[string]any, error) {
	page, err := a.qureoCall(ctx, s, "browser.observe", map[string]any{"mode": "full", "max_text": 20000.0})
	if err != nil {
		return nil, err
	}
	pg, _ := page["page"].(map[string]any)
	if eds, _ := pg["editors"].([]any); len(eds) > 0 {
		return pg, nil
	}
	// A freshly opened page can read as empty while it is still rendering. Walk it and read again, a bounded number of
	// times, so a page that is merely late is never mistaken for a page with nothing on it.
	for attempt := 0; attempt < 3; attempt++ {
		a.qureoSetStep(s, "Walking the page so its sections render")
		if _, err := a.qureoCall(ctx, s, "browser.prepare", map[string]any{}); err != nil {
			break
		}
		select {
		case <-ctx.Done():
			return pg, nil
		case <-time.After(700 * time.Millisecond):
		}
		again, err := a.qureoCall(ctx, s, "browser.observe", map[string]any{"mode": "full", "max_text": 20000.0})
		if err != nil {
			break
		}
		if pg2, _ := again["page"].(map[string]any); pg2 != nil {
			pg = pg2
			if eds, _ := pg["editors"].([]any); len(eds) > 0 {
				return pg, nil
			}
		}
	}
	// The page walk scrolls only the document. An exercise inside a nested scroll region, behind a collapsed panel or
	// below lazily mounted content is searched for by the adaptive navigation engine, which picks the region that
	// actually scrolls and changes strategy when scrolling makes no progress.
	a.qureoSetStep(s, "Searching nested and lazily loaded regions for an exercise editor")
	if r, err := a.qureoCall(ctx, s, "browser.nav", map[string]any{"op": "reach", "target": map[string]any{"css": qureoEditorCSS}, "timeout_ms": 20000.0, "visual": false, "task_state": "qureo: finding exercise"}); err == nil {
		if o := fmt.Sprint(r["outcome"]); o == "reached" || o == "no_action_needed" {
			if again, err := a.qureoCall(ctx, s, "browser.observe", map[string]any{"mode": "full", "max_text": 20000.0}); err == nil {
				if pg2, _ := again["page"].(map[string]any); pg2 != nil {
					return pg2, nil
				}
			}
		}
	}
	return pg, nil
}

// qureoEditorCSS matches the code editors the browser service can operate.
const qureoEditorCSS = ".ace_editor, .monaco-editor, .CodeMirror, .cm-editor, textarea"

// qureoCompleteGate settles a screen that waits behind a checkbox and follows the button it unblocks. It reports a
// gate it could not act on and returns false, so the caller can take an enabled route instead of forcing anything.
func (a *Agent) qureoCompleteGate(ctx context.Context, s *qureo.Session) bool {
	a.qureoSetStep(s, "Checking whether this screen waits behind a checkbox")
	out, err := a.qureoCall(ctx, s, "browser.gate", map[string]any{})
	if err != nil || out == nil || out["found"] != true {
		return a.qureoTestConfirmation(ctx, s)
	}
	if out["actionable"] != true {
		if reason := fmt.Sprint(out["reason"]); reason != "" && reason != "null" && reason != "<nil>" {
			a.log.Info("qureo session: a checkbox gate was not acted on", "reason", reason, "url", fmt.Sprint(out["url"]))
		}
		return a.qureoTestConfirmation(ctx, s)
	}
	if out["completed"] == true && out["navigated"] == true {
		a.publish("qureo.session", "", map[string]any{"event": "gate_completed", "url_after": out["url_after"]})
		return true
	}
	return a.qureoTestConfirmation(ctx, s)
}

// qureoAdvance follows the page's own route onward — the next lesson, the chapter review, the next chapter — by
// discovering the link the platform rendered, clicking it, and confirming the page actually changed.
func (a *Agent) qureoAdvance(ctx context.Context, s *qureo.Session) bool {
	a.qureoSetStep(s, "Looking for the page's own way forward")
	// Best effort: a page that is already mounted needs no preparation, and one that does not answer still has links.
	_, _ = a.qureoCall(ctx, s, "browser.prepare", map[string]any{})
	page, err := a.qureoCall(ctx, s, "browser.observe", map[string]any{"mode": "full", "max_text": 8000.0})
	if err != nil {
		return false
	}
	pg, _ := page["page"].(map[string]any)
	before := fmt.Sprint(pg["url"])
	// Solving can reveal another lazy exercise before a next-page link exists.
	// Re-read after preparation, and let the normal solver own the new editor.
	if editors, _ := pg["editors"].([]any); len(editors) > 0 && a.qureoNextEditableExercise(s, fmt.Sprint(pg["url"]), editors) >= 0 {
		a.qureoSetStep(s, "A newly revealed exercise is ready on the current page")
		return true
	}

	if a.qureoTryLearnedForward(ctx, s, pg) {
		return true
	}

	// The link, not a label guess: the page states where it can go next and with which URL.
	href, label := "", ""
	if found, err := a.qureoCall(ctx, s, "browser.links", map[string]any{"pattern": forwardLinkPattern, "include_buttons": true, "limit": 60.0}); err == nil {
		items, _ := found["items"].([]any)
		for _, raw := range items {
			it, _ := raw.(map[string]any)
			text, url := strings.TrimSpace(fmt.Sprint(it["text"])), fmt.Sprint(it["href"])
			if !nextLessonRe.MatchString(text) || url == "" || url == "null" || url == before {
				continue
			}
			href, label = url, text
			break
		}
	}
	if href != "" {
		a.qureoSetStep(s, "Following the page's own link: "+label)
		if out, err := a.qureoCall(ctx, s, "browser.act", map[string]any{"action": "click", "target": map[string]any{"text": label, "exact": true}}); err == nil {
			if ver, _ := out["verification"].(map[string]any); ver["navigation"] == true {
				return true
			}
		}
		// The control refused a direct click (an overlay or an animated wrapper): follow the same visible link.
		if _, err := a.qureoCall(ctx, s, "browser.navigate", map[string]any{"url": href}); err != nil {
			return false
		}
		return a.qureoWaitForNavigation(ctx, s, before)
	}

	// A course page lists its lessons as cards rather than links. Walk them in order, bounded, and take the first one
	// that opens a lesson with something to work in; a locked or empty one is left alone and the next is tried.
	if a.qureoOpenFirstUsableLesson(ctx, s, before) {
		return true
	}
	// No link was rendered, but a control with the same meaning may still be present.
	ctrls, _ := pg["controls"].([]any)
	for _, raw := range ctrls {
		c, _ := raw.(map[string]any)
		name := strings.TrimSpace(fmt.Sprint(c["name"]))
		if nextLessonRe.MatchString(name) {
			target := map[string]any{"name": name}
			if role := fmt.Sprint(c["role"]); role != "" && role != "null" {
				target["role"] = role
			}
			if _, err := a.qureoCall(ctx, s, "browser.act", map[string]any{"action": "click", "target": target}); err != nil {
				return false
			}
			return a.qureoWaitForNavigation(ctx, s, before)
		}
	}
	// Nothing forward was rendered where the page walk could see it: let the navigation engine discover a forward
	// control (including inside nested or lazily loaded regions), click it with recovery, and verify the transition.
	// Controls that start a test are never taken here.
	a.qureoSetStep(s, "Searching the page for its forward control (adaptive navigation)")
	if r, err := a.qureoCall(ctx, s, "browser.nav", map[string]any{"op": "advance", "task_state": "qureo: next lesson"}); err == nil && fmt.Sprint(r["outcome"]) == "completed" {
		if tr, _ := r["transition"].(map[string]any); tr["changed"] == true {
			a.publish("qureo.session", "", map[string]any{"event": "advanced", "how": "navigation engine", "url_after": tr["to"]})
			return true
		}
	}
	// Searching can mount a lesson-completion gate after the earlier gate probe.
	// Re-evaluate it once before declaring the page exhausted; never force disabled controls.
	if a.qureoCompleteGate(ctx, s) {
		return true
	}
	return false
}

// qureoTakeAssessment works a graded test the learner has authorised: it opens the test through the page's own
// control, reads each question, answers from the visible material and the solver, submits through the platform, and
// records the platform's own result. The outcome is recorded as an AI-completed assessment, never as human mastery.
func (a *Agent) qureoTakeAssessment(ctx context.Context, s *qureo.Session) bool {
	if s.Limits.TestAccount && a.qureoVisibleResults(ctx, s) {
		return true
	}
	// Already inside a test? Continue it. Otherwise open the one the page offers, through its own link. A single-page
	// app can render its question a moment after the navigation, so the screen is read more than once before it is
	// called empty.
	state, err := a.qureoCall(ctx, s, "browser.quiz", map[string]any{"op": "state"})
	for attempt := 0; attempt < 3 && err == nil && len(asAnySlice(state["options"])) == 0 && !qureo.NumberedQuestionQuestion(fmt.Sprint(state["question"])); attempt++ {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(700 * time.Millisecond):
		}
		state, err = a.qureoCall(ctx, s, "browser.quiz", map[string]any{"op": "state"})
	}
	label, url := "", fmt.Sprint(state["url"])
	inside := err == nil && assessmentStateInside(state)
	if !inside {
		if err != nil {
			a.log.Info("qureo assessment: the question could not be read", "err", err.Error())
		}
		found, err := a.qureoCall(ctx, s, "browser.links", map[string]any{"include_buttons": true, "limit": 80.0})
		if err != nil {
			return false
		}
		for _, raw := range asAnySlice(found["items"]) {
			it, _ := raw.(map[string]any)
			name := strings.TrimSpace(fmt.Sprint(it["text"]))
			if !qureo.IsAssessmentLabel(name) {
				continue
			}
			if u := fmt.Sprint(it["href"]); u != "" && u != "null" {
				label, url = name, u
				break
			}
			if s.Limits.TestAccount && fmt.Sprint(it["kind"]) == "button" {
				label = name
				url = ""
				break
			}
		}
		if label == "" {
			return false
		}
		a.qureoSetStep(s, "Opening the authorised assessment: "+label)
		if url == "" && s.Limits.TestAccount {
			_, err = a.qureoCall(ctx, s, "browser.nav", map[string]any{"op": "interact", "action": "click", "target": map[string]any{"role": "button", "name": label, "exact": true}, "policy": "operator"})
		} else {
			_, err = a.qureoCall(ctx, s, "browser.navigate", map[string]any{"url": url})
		}
		if err != nil {
			return false
		}
		if state, err = a.qureoCall(ctx, s, "browser.quiz", map[string]any{"op": "state"}); err != nil {
			return false
		}
	}
	if label == "" {
		label = "assessment"
	}
	if asAnyMap(state["buttons"])["start"] == true {
		a.qureoSetStep(s, "Starting the assessment")
		if _, err := a.qureoCall(ctx, s, "browser.quiz", map[string]any{"op": "start", "settle_ms": 800.0}); err != nil {
			return false
		}
	}
	answered, submitted := 0, 0
	seenQuestions := map[string]bool{}
	for step := 0; step < 60; step++ {
		if ctx.Err() != nil {
			return false
		}
		state, err := a.qureoCall(ctx, s, "browser.quiz", map[string]any{"op": "state"})
		if err != nil {
			break
		}
		identity := regexp.MustCompile(`(?i)(?:سؤال|question)\s*[0-9٠-٩]+`).FindString(fmt.Sprint(state["question"]))
		if identity != "" {
			if seenQuestions[identity] {
				if s.Limits.TestAccount && a.qureoVisibleResults(ctx, s) {
					return true
				}
				a.StopQureoSession("same question after advance: preserve content and diagnose transition; no duplicate execution")
				return true
			}
			seenQuestions[identity] = true
		}
		opts, _ := state["options"].([]any)
		// A test mixes questions: some are choices, some ask for code in the platform's editor.
		if len(opts) == 0 {
			if state["has_editor"] == true {
				if !a.qureoAnswerCodeQuestion(ctx, s, fmt.Sprintf("assessment question %d", step+1)) {
					a.StopQureoSession("code question did not verify; current page preserved for recovery, no advance or repeated submission")
					return true
				}
				answered++
				submitted++
				if _, err := a.qureoCall(ctx, s, "browser.quiz", map[string]any{"op": "advance", "settle_ms": 700.0}); err != nil {
					break
				}
				continue
			}
			break
		}
		question := fmt.Sprint(state["question"])
		choices := make([]any, 0, len(opts))
		texts := make([]any, 0, len(opts))
		for _, raw := range opts {
			o, _ := raw.(map[string]any)
			texts = append(texts, fmt.Sprint(o["text"]))
			choices = append(choices, map[string]any{"role": "radio", "name": fmt.Sprint(o["text"])})
		}
		a.qureoSetStep(s, fmt.Sprintf("Answering assessment question %d", step+1))
		// The solver sees the question exactly as the page shows it, with the options as the choices it may pick.
		ex := map[string]any{"is_exercise": true, "exercise_type": "multiple_choice", "language": "python",
			"statement": question, "choices": choices, "url": fmt.Sprint(state["url"])}
		_ = texts
		cand, err := a.qureoCall(ctx, s, "qureo.solve", map[string]any{"exercise": ex})
		choice := ""
		if err == nil && cand != nil {
			if c, ok := cand["choice"].(string); ok {
				choice = strings.TrimSpace(c)
			}
		} else if err != nil {
			a.log.Info("qureo assessment: the solver failed on a question", "err", err.Error())
		}
		if choice == "" || choice == "<nil>" {
			a.log.Info("qureo assessment: no grounded answer for a question", "question", truncate(question, 120), "url", url)
		} else {
			out, err := a.qureoCall(ctx, s, "browser.quiz", map[string]any{"op": "choose", "option": choice})
			if err != nil || out["verified"] != true {
				a.log.Info("qureo assessment: the selection was not verified", "choice", choice, "err", fmt.Sprint(err))
			} else {
				answered++
				submitted++
			}
		}
		if _, err := a.qureoCall(ctx, s, "browser.quiz", map[string]any{"op": "advance", "settle_ms": 700.0}); err != nil {
			break
		}
		url = fmt.Sprint(state["url"])
	}
	// The platform's own result, read back from the page it lands on.
	result, _ := a.qureoCall(ctx, s, "browser.observe", map[string]any{"mode": "full", "max_text": 4000.0})
	page, _ := result["page"].(map[string]any)
	text := fmt.Sprint(page["text"])
	verdict := ""
	for _, line := range strings.Split(text, "\n") {
		l := strings.TrimSpace(line)
		if l != "" && (strings.Contains(l, "PERFECT") || strings.Contains(l, "CLEAR") || strings.Contains(l, "RETRY") || strings.Contains(l, "نقاط") || strings.Contains(l, "نتيجة")) {
			verdict = l
			break
		}
	}
	a.qureoRecordAssessment(s, url, label, answered, verdict, text)
	// Inside a test the session stays with the test: falling through to exercise or lesson handling would fight the
	// same screen. Returning true lets the next cycle pick the assessment up where it stands.
	return inside || answered > 0
}

// qureoInAssessment reports whether the current page is a test screen: a visible question, answer options, or the
// control that starts one.
func (a *Agent) qureoInAssessment(ctx context.Context, s *qureo.Session) bool {
	st, err := a.qureoCall(ctx, s, "browser.quiz", map[string]any{"op": "state"})
	if err != nil || st == nil {
		a.log.Info("qureo session: the assessment probe failed", "err", fmt.Sprint(err))
		return false
	}
	if asAnyMap(st["buttons"])["start"] == true {
		return true
	}
	// Only a numbered question counts: a survey also has radio options but never says "سؤال N".
	q := strings.TrimSpace(fmt.Sprint(st["question"]))
	return qureo.NumberedQuestionQuestion(q)
}

// qureoAnswerCodeQuestion solves a code question inside an assessment through the same pipeline exercises use:
// read, solve, validate locally, enter, run once, and verify against what the platform shows.
func (a *Agent) qureoAnswerCodeQuestion(ctx context.Context, s *qureo.Session, label string) bool {
	a.qureoSetStep(s, "Answering "+label+" in the editor")
	read, err := a.qureoCall(ctx, s, "qureo.read_exercise", map[string]any{"editor_index": 0.0})
	if err != nil {
		a.log.Info("qureo assessment: the code question could not be read", "err", err.Error())
		return false
	}
	ex, _ := read["exercise"].(map[string]any)
	if ex["is_exercise"] != true {
		a.log.Info("qureo assessment: a code question did not read as an exercise", "reason", fmt.Sprint(ex["reason"]))
		return false
	}
	if state, err := a.qureoCall(ctx, s, "browser.quiz", map[string]any{"op": "state"}); err == nil && qureo.NumberedQuestionQuestion(fmt.Sprint(state["question"])) {
		ex["statement"] = state["question"]
	}
	cand, err := a.qureoCall(ctx, s, "qureo.solve", map[string]any{"exercise": ex, "request": "QUREO"})
	if err != nil || cand == nil {
		a.log.Info("qureo assessment: the solver produced nothing for a code question", "err", fmt.Sprint(err))
		return false
	}
	code := strings.TrimSpace(fmt.Sprint(cand["code"]))
	if code == "" || code == "<nil>" {
		a.log.Info("qureo assessment: the solver returned no code", "statement", truncate(fmt.Sprint(ex["statement"]), 90))
		return false
	}
	if _, err := a.qureoCall(ctx, s, "qureo.validate", map[string]any{"code": code, "exercise": ex, "language": "python"}); err != nil {
		a.log.Info("qureo assessment: the candidate did not validate", "code", code, "err", err.Error())
		return false
	}
	fill, err := a.qureoCall(ctx, s, "qureo.fill_editor", map[string]any{"code": code, "kind": "code", "editor": ex["editor"], "language": "python"})
	if err != nil || fill["verified"] != true {
		a.log.Info("qureo assessment: the code was not entered", "code", code, "verified", fmt.Sprint(fill["verified"]), "err", fmt.Sprint(err))
		return false
	}
	run, err := a.qureoCall(ctx, s, "qureo.run", map[string]any{"control": ex["run_control"], "editor_check": fill, "code": code, "kind": "code"})
	if err != nil {
		a.log.Info("qureo assessment: the run control failed", "err", err.Error())
		return false
	}
	ver, err := a.qureoCall(ctx, s, "qureo.verify", map[string]any{"code": code, "run": run, "fill": fill, "exercise": ex})
	if err != nil {
		a.log.Info("qureo assessment: verification failed to run", "err", err.Error())
		return false
	}
	ok := ver["verdict"] == "success"
	if !ok {
		a.log.Info("qureo assessment: the platform did not confirm the code answer", "verdict", fmt.Sprint(ver["verdict"]), "code", code)
	}
	return ok
}

// qureoRecordAssessment records an AI-completed assessment separately from exercises and from human mastery.
func (a *Agent) qureoRecordAssessment(s *qureo.Session, url, label string, answered int, verdict, page string) {
	l := a.qureoLoop
	l.mu.Lock()
	defer l.mu.Unlock()
	s.Completed = append(s.Completed, qureo.Outcome{URL: url, EditorIndex: -1, Statement: label, Status: "ASSESSMENT_WORKED",
		VerifiedBy: "platform_assessment_result", Attempts: answered,
		Reason: fmt.Sprintf("AI-completed assessment, %d questions answered; platform result: %s; not human mastery", answered, truncate(verdict, 120)),
		At:     time.Now().UTC()})
	s.Solved++
	s.Touch()
	a.saveQureoSession(s)
	a.publish("qureo.session", "", a.qureoSessionData(s))
}

// qureoOpenFirstUsableLesson walks the lesson cards a course or chapter page shows. It never opens a graded test:
// that is an assessment, and the vocabulary it excludes is a short declared list of assessment words rather than a
// fixed label. Each candidate is verified by what the page becomes, and an unhelpful page is left the way it was found.
func (a *Agent) qureoOpenFirstUsableLesson(ctx context.Context, s *qureo.Session, before string) bool {
	found, err := a.qureoCall(ctx, s, "browser.links", map[string]any{"include_buttons": true, "limit": 80.0})
	if err != nil {
		return false
	}
	items, _ := found["items"].([]any)
	if href := currentChapterLesson(before, items); href != "" {
		a.qureoSetStep(s, "Opening the current chapter's own lesson link")
		if _, err := a.qureoCall(ctx, s, "browser.navigate", map[string]any{"url": href}); err != nil {
			return false
		}
		return a.qureoWaitForNavigation(ctx, s, before)
	}
	var cards []string
	for _, raw := range items {
		it, _ := raw.(map[string]any)
		if fmt.Sprint(it["kind"]) != "button" {
			continue
		}
		name := strings.TrimSpace(fmt.Sprint(it["text"]))
		if name == "" || name == "null" || completedCard.MatchString(name) || qureo.IsAssessmentLabel(name) || !lessonCardRe.MatchString(name) {
			continue
		}
		cards = append(cards, name)
	}
	key := func(name string) string { return fmt.Sprint(before) + "|" + name }
	for i, name := range cards {
		if i >= 5 {
			break
		}
		l := a.qureoLoop
		l.mu.Lock()
		if l.triedCards == nil {
			l.triedCards = map[string]bool{}
		}
		tried := l.triedCards[key(name)]
		l.triedCards[key(name)] = true
		l.mu.Unlock()
		if tried {
			continue
		}
		a.qureoSetStep(s, "Opening the next lesson card: "+name)
		if _, err := a.qureoCall(ctx, s, "browser.act", map[string]any{"action": "click", "target": map[string]any{"text": name, "exact": true}}); err != nil {
			continue
		}
		if !a.qureoWaitForNavigation(ctx, s, before) {
			continue
		}
		page, err := a.qureoObservePage(ctx, s)
		if err != nil {
			return false
		}
		if reason := qureoLockedNotice(page); reason != "" {
			a.log.Info("qureo session: a lesson card led to locked content", "card", name, "reason", reason)
			// Back to the list and try the next card.
			if _, err := a.qureoCall(ctx, s, "browser.history", map[string]any{"op": "back"}); err == nil {
				if a.qureoWaitForNavigation(ctx, s, fmt.Sprint(page["url"])) {
					continue
				}
			}
			return false
		}
		if eds, _ := page["editors"].([]any); len(eds) > 0 {
			return true
		}
		return false
	}
	return false
}

// qureoLockedNotice reports the platform's locked-lessons notice on a page.
func qureoLockedNotice(page map[string]any) string {
	return qureo.LockedContentReason(fmt.Sprint(page["text"]))
}

// qureoWaitForNavigation confirms the page really moved, so an accepted click is never assumed to have advanced.
func (a *Agent) qureoWaitForNavigation(ctx context.Context, s *qureo.Session, before string) bool {
	for i := 0; i < 40; i++ {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(400 * time.Millisecond):
		}
		p, err := a.qureoCall(ctx, s, "browser.observe", map[string]any{"mode": "compact", "max_text": 1000.0})
		if err != nil {
			continue
		}
		if q, _ := p["page"].(map[string]any); fmt.Sprint(q["url"]) != before {
			return true
		}
	}
	return false
}

// qureoToolErr classifies a tool failure that is worth retrying: timeouts, elements not found and a page that is
// still settling are transient, while a real refusal is not.
func qureoToolErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"timeout", "not found", "ambiguous", "detached", "not visible", "intercepted", "execution context", "temporarily"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// qureoRetry retries a transient browser failure a bounded number of times before giving up.
func (a *Agent) qureoRetry(ctx context.Context, s *qureo.Session, name string, args map[string]any) (map[string]any, error) {
	var out map[string]any
	var err error
	for attempt := 1; ; attempt++ {
		out, err = a.qureoCall(ctx, s, name, args)
		if err == nil || attempt >= 3 || !qureoToolErr(err) || ctx.Err() != nil {
			return out, err
		}
		a.log.Warn("qureo session: retrying a transient failure", "tool", name, "attempt", attempt, "err", err)
		select {
		case <-ctx.Done():
			return out, err
		case <-time.After(time.Duration(attempt) * 700 * time.Millisecond):
		}
	}
}

// qureoSolveOne runs the single-exercise pipeline, with bounded repair, and records the outcome.
func (a *Agent) qureoSolveOne(ctx context.Context, s *qureo.Session, url string, idx int) sessionResult {
	key := qureo.Key(url, idx)
	step := func(name string) { a.qureoSetStep(s, name) }

	step(fmt.Sprintf("Reading exercise %d", idx+1))
	read, err := a.qureoCall(ctx, s, "qureo.read_exercise", map[string]any{"editor_index": float64(idx)})
	if err != nil {
		return sessionResult{err: err}
	}
	ex, _ := read["exercise"].(map[string]any)
	if ex["is_exercise"] != true {
		a.qureoRecordSkipped(s, url, idx, "no exercise in this section")
		return sessionResult{}
	}
	kind := "code"
	if fmt.Sprint(ex["exercise_type"]) == "multiple_choice" {
		kind = "choice"
	}
	l := a.qureoLoop
	l.mu.Lock()
	s.Exercise = shortExercise(ex)
	l.mu.Unlock()

	// No expected result is visible in the statement: open the exercise's own example panel and use what it reveals.
	revealed := ""
	if typed := decodeExercise(ex); len(qureo.ExpectedPrintedTexts(typed)) == 0 && len(typed.Examples) == 0 {
		if ex2, expected, ok := a.qureoRevealExample(ctx, s, idx, ex); ok {
			ex, revealed = ex2, expected
		}
	}
	// Already finished before this session touched it: the result area shows the expected output and we have not run
	// anything here yet. Once this session has attempted the exercise, its result area is our own output.
	l.mu.Lock()
	untouched := s.Retries[key] == 0
	l.mu.Unlock()
	if ref, explicit := qureo.ShownProgram(decodeExercise(ex)); explicit {
		untouched = untouched && qureo.SameProgram(ref, fmt.Sprint(ex["starter_code"]))
	}
	if untouched {
		if shown := qureo.ConsoleShowsExpected(fmt.Sprint(read["section_text"]), qureo.ExpectedOutputs(decodeExercise(ex))); shown != "" {
			a.qureoMarkAlreadyDone(s, url, idx, ex, shown)
			return sessionResult{}
		}
	}
	// The doctrine decides what this section needs: solve it, run the shown program unchanged, or leave it alone.
	policy := readPolicy(read)
	switch policy.Action {
	case qureo.ActSkip:
		a.qureoRecordSkipped(s, url, idx, fmt.Sprintf("%s (%s)", policy.Reason, policy.Kind))
		return sessionResult{}
	case qureo.ActRunAsIs, qureo.ActShowError:
		return a.qureoRunShownProgram(ctx, s, url, idx, ex, read, policy)
	case qureo.ActFillBlanks:
		// A complete visible reference can determine different values per blank.
		// Use the validated program/editor adapter, never repeat one guessed value.
		if _, explicit := qureo.ShownProgram(decodeExercise(ex)); !explicit {
			return a.qureoFillBlanksAndRun(ctx, s, url, idx, ex, read)
		}
	}

	var last map[string]any
	attempts := 0
	for {
		if ctx.Err() != nil {
			return sessionResult{err: ctx.Err()}
		}
		l.mu.Lock()
		attempts = s.Attempt(key)
		l.mu.Unlock()
		if attempts > s.Limits.MaxAttemptsPerExercise {
			a.qureoRecordFailed(s, url, idx, last, fmt.Sprintf("no verified solution after %d attempts", s.Limits.MaxAttemptsPerExercise))
			return sessionResult{}
		}

		step(fmt.Sprintf("Solving (attempt %d)", attempts))
		solveArgs := map[string]any{"exercise": ex, "attempt": float64(attempts - 1)}
		if last != nil {
			solveArgs["feedback"] = last["feedback"]
			solveArgs["previous"] = last["code"]
			// Repair only makes sense against what was tried, so the previous candidate is always named.
			if fb := fmt.Sprint(last["feedback"]); fb == "" || fb == "<nil>" {
				solveArgs["feedback"] = fmt.Sprint(last["status"])
			}
		}
		cand, err := a.qureoCall(ctx, s, "qureo.solve", solveArgs)
		if err != nil {
			if ctx.Err() != nil {
				return sessionResult{err: err}
			}
			// No further grounded candidate (for example the model repeated an identical program): that is this
			// exercise's outcome, not the session's end.
			a.qureoRecordFailed(s, url, idx, last, "no further grounded candidate: "+err.Error())
			return sessionResult{}
		}
		code := fmt.Sprint(cand["code"])
		if kind == "choice" {
			code = fmt.Sprint(cand["choice"])
		}
		if strings.TrimSpace(code) == "" {
			a.qureoRecordFailed(s, url, idx, last, "the solver produced no candidate")
			return sessionResult{}
		}

		step("Validating the candidate")
		val, err := a.qureoCall(ctx, s, "qureo.validate", map[string]any{"code": code, "exercise": ex, "kind": kind, "language": fmt.Sprint(ex["language"])})
		if err != nil {
			return sessionResult{err: err}
		}
		ok := val["ok"] == true || val["ast_ok"] == true
		if !ok {
			last = map[string]any{"code": code, "status": "INVALID", "feedback": fmt.Sprint(val["feedback"])}
			continue
		}

		step("Entering it in the editor")
		fillArgs := map[string]any{"code": code, "kind": kind, "editor": ex["editor"], "language": fmt.Sprint(ex["language"])}
		if kind == "choice" {
			fillArgs["choice"] = code
		}
		fill, err := a.qureoRetry(ctx, s, "qureo.fill_editor", fillArgs)
		if err != nil {
			if ctx.Err() != nil {
				return sessionResult{err: err}
			}
			last = map[string]any{"code": code, "status": "NOT_ENTERED", "feedback": err.Error()}
			continue
		}
		if fill["verified"] != true {
			last = map[string]any{"code": code, "status": "NOT_ENTERED", "feedback": fmt.Sprint(fill["attempts"])}
			continue
		}

		step("Running it on the platform")
		runArgs := map[string]any{"code": code, "kind": kind, "editor_check": fill, "control": ex["run_control"]}
		if kind == "choice" {
			runArgs["choice"] = code
		}
		run, err := a.qureoRetry(ctx, s, "qureo.run", runArgs)
		if err != nil {
			var need *tools.ErrApprovalRequired
			if errors.As(err, &need) || strings.Contains(err.Error(), "approval") {
				a.qureoRecordSkipped(s, url, idx, "the only execution control submits the answer and needs the user's approval")
				return sessionResult{}
			}
			if ctx.Err() != nil {
				return sessionResult{err: err}
			}
			// The control did not respond: this attempt failed, the next one may not.
			last = map[string]any{"code": code, "status": "NOT_RUN", "feedback": err.Error()}
			continue
		}

		step("Verifying the platform's result")
		ver, err := a.qureoRetry(ctx, s, "qureo.verify", map[string]any{"code": code, "kind": kind, "run": run, "fill": fill, "exercise": ex})
		if err != nil {
			if ctx.Err() != nil {
				return sessionResult{err: err}
			}
			last = map[string]any{"code": code, "status": "UNVERIFIED", "feedback": err.Error()}
			continue
		}
		if fmt.Sprint(ver["status"]) == "SOLVED" {
			if _, err := a.qureoCall(ctx, s, "qureo.record_attempt", map[string]any{"check": ver, "exercise": ex, "code": code, "kind": kind,
				"duration_ms": sessionDurationMS(run["wait_ms"]), "strategy": fmt.Sprint(cand["strategy"]), "provider": cand["provider"]}); err != nil {
				a.log.Warn("qureo session: record attempt", "err", err)
			}
			l.mu.Lock()
			reason := ""
			if revealed != "" {
				reason = "verified against the expected result revealed from the exercise's example panel: " + revealed
			}
			s.RecordSolved(qureo.Outcome{URL: url, EditorIndex: idx, Fingerprint: fmt.Sprint(ex["fingerprint"]), Statement: shortStatement(ex),
				Code: code, VerifiedBy: fmt.Sprint(ver["verified_by"]), Attempts: attempts, Reason: reason})
			a.saveQureoSession(s)
			// Snapshot while the lock is held: the session is written concurrently by the worker.
			data := a.qureoSessionData(s)
			l.mu.Unlock()
			a.publish("qureo.session", "", data)
			return sessionResult{}
		}
		// The platform ran the program but showed no verdict and the page carries no expected result to compare
		// with: a different candidate cannot change that, so the exercise is recorded honestly instead of retried.
		if st := fmt.Sprint(ver["status"]); st == "ATTEMPTED" || st == "UNVERIFIED" {
			// Nothing about a different candidate could change this, so the exercise is closed for this session.
			a.qureoRecordFailed(s, url, idx, map[string]any{"code": code, "status": st, "feedback": fmt.Sprint(ver["feedback"])},
				"the platform showed no pass or fail and the page shows no expected result to compare the output with")
			return sessionResult{}
		}
		last = map[string]any{"code": code, "status": fmt.Sprint(ver["status"]), "feedback": fmt.Sprint(ver["feedback"])}
	}
}

// qureoRecordFailed records a failure with the evidence that explains it.
func (a *Agent) qureoRecordFailed(s *qureo.Session, url string, idx int, last map[string]any, reason string) {
	l := a.qureoLoop
	l.mu.Lock()
	defer l.mu.Unlock()
	// A recorded failure ends this exercise for the session: it is never picked again in a later cycle.
	s.Retries[qureo.Key(url, idx)] = s.Limits.MaxAttemptsPerExercise
	code, verified := "", ""
	attempts := s.Retries[qureo.Key(url, idx)]
	if last != nil {
		code = fmt.Sprint(last["code"])
		if fb := fmt.Sprint(last["feedback"]); fb != "" && fb != "<nil>" {
			reason = reason + ": " + fb
		}
	}
	if r, _ := last["verified_by"].(string); r != "" {
		verified = r
	}
	s.RecordFailure(qureo.Outcome{URL: url, EditorIndex: idx, Status: "FAILED", Code: code, VerifiedBy: verified, Attempts: attempts, Reason: shortReason(reason)})
	a.saveQureoSession(s)
	a.publish("qureo.session", "", a.qureoSessionData(s))
}

// qureoRevealExample opens the exercise's own example panel and returns the exercise with the revealed expected
// result attached. ok is false when the page shows no panel or nothing readable inside it.
func (a *Agent) qureoRevealExample(ctx context.Context, s *qureo.Session, idx int, ex map[string]any) (map[string]any, string, bool) {
	a.qureoSetStep(s, "Opening the example result panel")
	out, err := a.qureoTool(ctx, s, "qureo.reveal_example", map[string]any{"editor_index": float64(idx), "exercise": ex})
	if err != nil || out == nil || out["found"] != true {
		return ex, "", false
	}
	expected, _ := out["expected"].([]any)
	if len(expected) == 0 {
		return ex, "", false
	}
	merged := make([]any, 0, len(expected))
	first := ""
	for _, raw := range expected {
		e, _ := raw.(map[string]any)
		item := map[string]any{"input": fmt.Sprint(e["input"]), "output": fmt.Sprint(e["output"])}
		merged = append(merged, item)
		if first == "" {
			first = fmt.Sprint(e["output"])
		}
	}
	exCopy := make(map[string]any, len(ex)+1)
	for k, v := range ex {
		exCopy[k] = v
	}
	exCopy["examples"] = merged
	exCopy["expected_source"] = "exercise example panel"
	a.publish("qureo.session", "", map[string]any{"event": "example_revealed", "expected": first, "editor_index": idx})
	return exCopy, first, true
}

// qureoTool runs a tool without the retry wrapper used for browser actions.
func (a *Agent) qureoTool(ctx context.Context, s *qureo.Session, name string, args map[string]any) (map[string]any, error) {
	return a.qureoCall(ctx, s, name, args)
}

// readPolicy reads the doctrine decision a section carries.
func readPolicy(read map[string]any) qureo.SectionPolicy {
	p, _ := read["policy"].(map[string]any)
	return qureo.SectionPolicy{Kind: qureo.ExerciseKind(fmt.Sprint(p["kind"])), Action: qureo.SectionAction(fmt.Sprint(p["action"])), Reason: fmt.Sprint(p["reason"])}
}

// qureoFillBlanksAndRun fills the exercise's visible blank inputs from its own shown program and runs it. It never
// guesses: when the page does not determine the value, the exercise is recorded and the session moves on.
func (a *Agent) qureoFillBlanksAndRun(ctx context.Context, s *qureo.Session, url string, idx int, ex, read map[string]any) sessionResult {
	a.qureoSetStep(s, "Filling the visible blanks")
	out, err := a.qureoTool(ctx, s, "qureo.fill_blanks", map[string]any{"editor_index": float64(idx), "exercise": ex})
	if err != nil {
		if ctx.Err() != nil {
			return sessionResult{err: err}
		}
		a.qureoRecordFailed(s, url, idx, nil, "the blank inputs could not be filled: "+err.Error())
		return sessionResult{}
	}
	if out["filled"] != true {
		a.qureoRecordSkipped(s, url, idx, fmt.Sprint(out["reason"]))
		return sessionResult{}
	}
	res := a.qureoRunShownProgram(ctx, s, url, idx, ex, read, qureo.SectionPolicy{Kind: qureo.KindFillBlanks, Action: qureo.ActRunAsIs,
		Reason: "the blanks were filled from the page's own program"})
	return res
}

// qureoRunShownProgram executes the program the page already holds, without rewriting it: a read-only example run, or
// an exercise that asks for the error in the shown program. The platform's own response is the evidence.
func (a *Agent) qureoRunShownProgram(ctx context.Context, s *qureo.Session, url string, idx int, ex, read map[string]any, policy qureo.SectionPolicy) sessionResult {
	a.qureoSetStep(s, "Running the program as shown")
	shown := fmt.Sprint(read["section_text"])
	// Nothing is entered, so the fill proof is "the page's own content": the empty program's hash is what ran.
	fill := map[string]any{"verified": true, "code_hash": qureo.CodeHash(""), "kind": "code", "editor": ex["editor"], "unchanged": true}
	run, err := a.qureoRetry(ctx, s, "qureo.run", map[string]any{"code": "", "kind": "code", "editor_check": fill,
		"control": ex["run_control"], "timeout_s": 45.0})
	if err != nil {
		if ctx.Err() != nil {
			return sessionResult{err: err}
		}
		a.qureoRecordFailed(s, url, idx, nil, "the shown program could not be run: "+err.Error())
		return sessionResult{}
	}
	ev, _ := run["evidence"].(map[string]any)
	lines := stringSlice(ev["new_lines"])
	errors := stringSlice(ev["new_errors"])
	if policy.Action == qureo.ActShowError {
		shownError := ""
		for _, l := range append(append([]string{}, lines...), errors...) {
			if qureo.IsErrorLine(l) {
				shownError = l
				break
			}
		}
		if shownError != "" {
			l := a.qureoLoop
			l.mu.Lock()
			s.RecordSolved(qureo.Outcome{URL: url, EditorIndex: idx, Fingerprint: fmt.Sprint(ex["fingerprint"]), Statement: shortStatement(ex),
				Code: "(shown program, unchanged)", VerifiedBy: "platform_error_demonstration", Attempts: 1,
				Reason: "the platform displayed the error the exercise asks to find: " + shownError})
			a.saveQureoSession(s)
			// Snapshot while the lock is held: the session is written concurrently by the worker.
			data := a.qureoSessionData(s)
			l.mu.Unlock()
			a.publish("qureo.session", "", data)
			return sessionResult{}
		}
		a.qureoRecordFailed(s, url, idx, nil, "the shown program produced no visible error to confirm the demonstration")
		return sessionResult{}
	}
	// A read-only example run is complete when the result area shows the exercise's expected output.
	if expected := qureo.ConsoleShowsExpected(shown, qureo.ExpectedOutputs(decodeExercise(ex))); expected != "" {
		l := a.qureoLoop
		l.mu.Lock()
		s.RecordSolved(qureo.Outcome{URL: url, EditorIndex: idx, Fingerprint: fmt.Sprint(ex["fingerprint"]), Statement: shortStatement(ex),
			Code: "(shown program, unchanged)", VerifiedBy: "platform_result_of_shown_program", Attempts: 1, Reason: "the platform shows " + expected})
		a.saveQureoSession(s)
		// Snapshot while the lock is held: the session is written concurrently by the worker.
		data := a.qureoSessionData(s)
		l.mu.Unlock()
		a.publish("qureo.session", "", data)
		return sessionResult{}
	}
	a.qureoRecordFailed(s, url, idx, nil, fmt.Sprintf("the shown program ran but the result area does not show an expected output (%v)", lines))
	return sessionResult{}
}

func stringSlice(v any) []string {
	a, _ := v.([]any)
	out := make([]string, 0, len(a))
	for _, x := range a {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// qureoMarkAlreadyDone records an exercise whose result the platform already displays.
func (a *Agent) qureoMarkAlreadyDone(s *qureo.Session, url string, idx int, ex map[string]any, shown string) {
	l := a.qureoLoop
	l.mu.Lock()
	defer l.mu.Unlock()
	s.Skipped++
	s.Completed = append(s.Completed, qureo.Outcome{URL: url, EditorIndex: idx, Fingerprint: fmt.Sprint(ex["fingerprint"]),
		Statement: shortStatement(ex), Status: "ALREADY_COMPLETED", VerifiedBy: "platform_console_shows_result",
		Reason: "the platform already shows " + shown + " for this exercise", At: time.Now().UTC()})
	s.Touch()
	a.saveQureoSession(s)
	a.publish("qureo.session", "", a.qureoSessionData(s))
}

// qureoRecordSkipped records an exercise the session deliberately did not run.
func (a *Agent) qureoRecordSkipped(s *qureo.Session, url string, idx int, reason string) {
	l := a.qureoLoop
	l.mu.Lock()
	defer l.mu.Unlock()
	s.RecordSkipped(qureo.Outcome{URL: url, EditorIndex: idx, Reason: reason})
	// A skipped exercise must not be retried in a tight loop either.
	s.Retries[qureo.Key(url, idx)] = s.Limits.MaxAttemptsPerExercise
	a.saveQureoSession(s)
	a.publish("qureo.session", "", a.qureoSessionData(s))
}

func shortStatement(ex map[string]any) string {
	s := strings.Join(strings.Fields(fmt.Sprint(ex["statement"])), " ")
	if len([]rune(s)) > 160 {
		s = string([]rune(s)[:160]) + "…"
	}
	return s
}

func shortExercise(ex map[string]any) string {
	first := shortStatement(ex)
	if i := strings.IndexAny(first, "\n"); i > 0 {
		first = first[:i]
	}
	return first
}

func shortReason(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) > 300 {
		s = string([]rune(s)[:300]) + "…"
	}
	return s
}

// Tool schemas consume JSON numbers even when an in-process handler returns int64.
func sessionDurationMS(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	default:
		return 0
	}
}

func testAccountToolApproval(s *qureo.Session, name string) bool {
	return s.Limits.TestAccount && (name == "qureo.run" || name == "browser.quiz")
}

func assessmentStateInside(state map[string]any) bool {
	return len(asAnySlice(state["options"])) > 0 || asAnyMap(state["buttons"])["start"] == true || (state["has_editor"] == true && qureo.NumberedQuestionQuestion(fmt.Sprint(state["question"])))
}

// A final-results dialog is a separate UI stage, not another code question.
func (a *Agent) qureoVisibleResults(ctx context.Context, s *qureo.Session) bool {
	read, err := a.qureoCall(ctx, s, "browser.observe", map[string]any{"mode": "full"})
	if err != nil {
		return false
	}
	pg := asAnyMap(read["page"])
	if !qureo.PageIsAssessment(fmt.Sprint(pg["text"])) {
		return false
	}
	n := 0
	for _, raw := range asAnySlice(pg["controls"]) {
		c := asAnyMap(raw)
		if c["role"] == "button" && c["name"] == "عرض النتائج" && c["disabled"] != true {
			n++
		}
	}
	if n != 1 {
		return false
	}
	a.qureoSetStep(s, "Following the visible final-results dialog; no code resubmission")
	_, err = a.qureoCall(ctx, s, "browser.nav", map[string]any{"op": "interact", "action": "click", "target": map[string]any{"role": "button", "name": "عرض النتائج", "exact": true}, "policy": "operator"})
	return err == nil && a.qureoWaitForNavigation(ctx, s, fmt.Sprint(pg["url"]))
}

var completedCard = regexp.MustCompile(`(?i)\b(?:CLEAR|PERFECT)\s*$`)

func currentChapterLesson(before string, items []any) string {
	// Only the chapter's own rendered lecture links, never guessed lesson URLs.
	if !regexp.MustCompile(`/chapter/[0-9]+/?$`).MatchString(before) {
		return ""
	}
	prefix := strings.TrimSuffix(before, "/") + "/lecture/"
	for _, raw := range items {
		item := asAnyMap(raw)
		href := fmt.Sprint(item["href"])
		if item["kind"] == "link" && strings.HasPrefix(href, prefix) && !completedCard.MatchString(fmt.Sprint(item["text"])) {
			return href
		}
	}
	return ""
}

// Read-only examples and completed editors are observable content, not edit targets.
func (a *Agent) qureoNextEditableExercise(s *qureo.Session, url string, editors []any) int {
	l := a.qureoLoop
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, raw := range editors {
		if asAnyMap(raw)["locked"] == true {
			continue
		}
		key := qureo.Key(url, i)
		if !s.IsCompleted(key) && !s.Exhausted(key) {
			return i
		}
	}
	return -1
}
