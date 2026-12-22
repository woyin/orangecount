// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");

package query

import (
	"fmt"
	"strings"
	"unicode"
)

// ExpandBQLShorthand expands the BALANCES and JOURNAL query shorthands into
// their explicit SELECT form. Ordinary statements are returned unchanged with
// expanded=false.
func ExpandBQLShorthand(text string) (string, bool, error) {
	trimmed := strings.TrimSpace(text)
	for strings.HasSuffix(trimmed, ";") {
		trimmed = strings.TrimSpace(strings.TrimSuffix(trimmed, ";"))
	}
	if trimmed == "" {
		return text, false, nil
	}
	if rest, ok := stripLeadingKeyword(trimmed, "BALANCES"); ok {
		expanded, err := expandBalancesShorthand(rest)
		if err != nil {
			return "", false, err
		}
		return expanded, true, nil
	}
	if rest, ok := stripLeadingKeyword(trimmed, "JOURNAL"); ok {
		expanded, err := expandJournalShorthand(rest)
		if err != nil {
			return "", false, err
		}
		return expanded, true, nil
	}
	return text, false, nil
}

func expandBalancesShorthand(rest string) (string, error) {
	expr, condition, err := parseShorthandClauses("BALANCES", rest)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("SELECT account, sum(")
	b.WriteString(expr)
	b.WriteString(") AS position FROM postings")
	if condition != "" {
		b.WriteString(" WHERE ")
		b.WriteString(condition)
	}
	b.WriteString(" GROUP BY account ORDER BY account")
	return b.String(), nil
}

func expandJournalShorthand(rest string) (string, error) {
	rest = strings.TrimSpace(rest)
	pattern := ""
	hasPattern := false
	if rest != "" && (rest[0] == '\'' || rest[0] == '"') {
		consumed, remaining, err := consumeQuotedPattern(rest)
		if err != nil {
			return "", err
		}
		pattern, hasPattern = consumed, true
		rest = strings.TrimSpace(remaining)
	}
	expr, condition, err := parseShorthandClauses("JOURNAL", rest)
	if err != nil {
		return "", err
	}
	filters := make([]string, 0, 2)
	if hasPattern {
		filters = append(filters, "account ~ "+quoteBQLString(pattern))
	}
	if condition != "" {
		if hasPattern && containsTopLevelOr(condition) {
			condition = "(" + condition + ")"
		}
		filters = append(filters, condition)
	}
	var b strings.Builder
	b.WriteString("SELECT date, flag, payee, narration, ")
	b.WriteString(expr)
	b.WriteString(", balance FROM postings")
	if len(filters) > 0 {
		b.WriteString(" WHERE ")
		b.WriteString(strings.Join(filters, " AND "))
	}
	b.WriteString(" ORDER BY date")
	return b.String(), nil
}

// parseShorthandClauses consumes the optional AT and WHERE clauses shared by
// the BALANCES and JOURNAL shorthands.
func parseShorthandClauses(name, rest string) (string, string, error) {
	expr := "position"
	condition := ""
	seenAT := false
	rest = strings.TrimSpace(rest)
	for rest != "" {
		if after, ok := stripLeadingKeyword(rest, "AT"); ok {
			if seenAT {
				return "", "", fmt.Errorf("%s accepts at most one AT clause", name)
			}
			atom, remaining := splitFirstWord(after)
			switch strings.ToUpper(atom) {
			case "COST":
				expr = "cost(position)"
			case "UNITS":
				expr = "units(position)"
			case "VALUE":
				expr = "value(position)"
			case "":
				return "", "", fmt.Errorf("%s AT requires COST, UNITS or VALUE", name)
			default:
				return "", "", fmt.Errorf("invalid AT clause %q in %s: expected COST, UNITS or VALUE", atom, name)
			}
			seenAT = true
			rest = strings.TrimSpace(remaining)
			continue
		}
		if after, ok := stripLeadingKeyword(rest, "WHERE"); ok {
			condition = strings.TrimSpace(after)
			if condition == "" {
				return "", "", fmt.Errorf("%s WHERE requires a condition", name)
			}
			rest = ""
			break
		}
		return "", "", fmt.Errorf("unexpected tokens in %s shorthand: %q", name, rest)
	}
	return expr, condition, nil
}

// stripLeadingKeyword matches keyword case-insensitively at the start of text
// and returns the trimmed remainder. A keyword must end at a word boundary.
func stripLeadingKeyword(text, keyword string) (string, bool) {
	if len(text) < len(keyword) || !strings.EqualFold(text[:len(keyword)], keyword) {
		return "", false
	}
	rest := text[len(keyword):]
	if rest != "" && !unicode.IsSpace(rune(rest[0])) {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

func splitFirstWord(text string) (string, string) {
	text = strings.TrimSpace(text)
	for i, r := range text {
		if unicode.IsSpace(r) {
			return text[:i], text[i:]
		}
	}
	return text, ""
}

// consumeQuotedPattern reads a single- or double-quoted account pattern and
// keeps backslash escapes verbatim so regular expression syntax survives.
func consumeQuotedPattern(text string) (string, string, error) {
	quote := text[0]
	var raw strings.Builder
	for i := 1; i < len(text); {
		c := text[i]
		if c == '\\' && i+1 < len(text) {
			raw.WriteByte(c)
			raw.WriteByte(text[i+1])
			i += 2
			continue
		}
		if c == quote {
			return raw.String(), text[i+1:], nil
		}
		raw.WriteByte(c)
		i++
	}
	return "", "", fmt.Errorf("unterminated quoted account pattern")
}

// quoteBQLString emits a single-quoted BQL string literal escaping backslashes
// and single quotes so the lexer returns the original pattern text.
func quoteBQLString(value string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '\\' || c == '\'' {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	b.WriteByte('\'')
	return b.String()
}

// containsTopLevelOr reports whether condition has an OR outside quotes and
// parentheses, which decides whether combining it with a pattern filter needs
// explicit parentheses.
func containsTopLevelOr(condition string) bool {
	depth := 0
	var quote byte
	for i := 0; i < len(condition); i++ {
		c := condition[i]
		if quote != 0 {
			if c == '\\' {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && (c == 'O' || c == 'o') && i+2 < len(condition) &&
				(condition[i+1] == 'R' || condition[i+1] == 'r') {
				beforeOK := i == 0 || !isWordByte(condition[i-1])
				afterOK := i+2 == len(condition) || !isWordByte(condition[i+2])
				if beforeOK && afterOK {
					return true
				}
			}
		}
	}
	return false
}

func isWordByte(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
