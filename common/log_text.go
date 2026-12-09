package common

import (
	_ "embed"
	"fmt"
	"strings"
)

// Server log lines are English. logTextZhCN holds the Chinese text of the
// lines that have one, keyed by their English format.
//
//go:embed log_text.zh-CN.json
var logTextZhCN []byte

// logTexts is the translation table DEFAULT_LANGUAGE selected; nil prints English.
var logTexts map[string]string

// SetLogLanguage defaults server logs to Chinese when no language is configured.
func SetLogLanguage(language string) {
	logTexts = nil
	language = strings.ToLower(strings.TrimSpace(language))
	if language != "" && !strings.HasPrefix(language, "zh") {
		return
	}
	_ = Unmarshal(logTextZhCN, &logTexts)
}

// LogText formats a server log line in the language of DEFAULT_LANGUAGE. format is
// the English text and the key of its translation in log_text.zh-CN.json.
func LogText(format string, args ...any) string {
	if translated, ok := logTexts[format]; ok {
		return fmt.Sprintf(translated, args...)
	}
	return fmt.Sprintf(format, args...)
}
