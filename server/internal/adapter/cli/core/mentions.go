package core

import (
	"strings"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// wordJoiner is invisible and has no width. Behind an @ it leaves the text
// readable to a model while no CLI takes what follows for a file to attach.
const wordJoiner = "\u2060"

// NeutralizeMentions marks every @ a CLI could read as a file mention. An @
// right behind an ASCII letter or digit, as in an email address, is not one.
func NeutralizeMentions(text string) string {
	if !strings.Contains(text, "@") {
		return text
	}
	var b strings.Builder
	b.Grow(len(text) + 16)
	for i := 0; i < len(text); i++ {
		b.WriteByte(text[i])
		if text[i] == '@' && (i == 0 || !asciiAlnum(text[i-1])) {
			b.WriteString(wordJoiner)
		}
	}
	return b.String()
}

// RestoreMentions undoes NeutralizeMentions in a model's answer.
func RestoreMentions(text string) string {
	return strings.ReplaceAll(text, "@"+wordJoiner, "@")
}

func asciiAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// RestoreResponse is RestoreMentions on a limited run's answer.
func RestoreResponse(files domain.FileAccess, resp domain.AgentResponse) domain.AgentResponse {
	if files.Limited() {
		resp.Message.Content = RestoreMentions(resp.Message.Content)
	}
	return resp
}
