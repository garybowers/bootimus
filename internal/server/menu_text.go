package server

import (
	"strings"
	"unicode"
)

func ipxeText(text string) string {
	text = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return ' '
		}
		return character
	}, text)
	text = strings.ReplaceAll(text, "${", "$ {")
	words := strings.Fields(text)
	for i, word := range words {
		switch {
		case word == "&&":
			words[i] = "&"
		case word == "||":
			words[i] = "|"
		case word == ";":
			words[i] = ","
		case strings.HasPrefix(word, "#"):
			words[i] = strings.TrimLeft(word, "#")
		}
	}
	return strings.TrimSpace(strings.Join(words, " "))
}
