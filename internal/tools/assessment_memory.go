package tools

import (
	"github.com/apex-agent/apex/internal/qureo"
	"net/url"
	"regexp"
)

var assessmentAnswerPath = regexp.MustCompile(`(?i)/(review|test|exam|quiz|assessment)(/|$)`)

func assessmentAnswerContext(rawURL, statement string) bool {
	u, err := url.Parse(rawURL)
	return qureo.NumberedQuestionQuestion(statement) || (err == nil && assessmentAnswerPath.MatchString(u.Path))
}
