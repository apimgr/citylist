package server

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
)

type cssLayerFrame struct {
	layer string
	print bool
}

type cssSpecificity struct {
	ids     int
	classes int
	types   int
}

func TestEmbeddedStylesheetsFollowCSSArchitecture(t *testing.T) {
	if got := "@layer reset, tokens, base, components, pages, utilities;"; !strings.HasPrefix(stringMustRead(t, "static/css/common.css"), got) {
		t.Fatalf("common.css must begin with the canonical layer order %q", got)
	}

	err := fs.WalkDir(staticFS, "static", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".css") {
			return nil
		}
		content, err := staticFS.ReadFile(path)
		if err != nil {
			return err
		}
		firstParty := !strings.Contains(path, "/vendor/")
		if firstParty {
			if err := checkFirstPartyStylesheet(path, content); err != nil {
				return err
			}
		}
		return parseStylesheet(path, content)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func stringMustRead(t *testing.T, path string) string {
	t.Helper()
	content, err := staticFS.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func parseStylesheet(path string, source []byte) error {
	parser := css.NewParser(parse.NewInput(bytes.NewReader(source)), false)
	for {
		grammar, _, _ := parser.Next()
		if grammar != css.ErrorGrammar {
			continue
		}
		if err := parser.Err(); err != nil && !errors.Is(err, io.EOF) {
			return errors.New(path + ": invalid CSS: " + err.Error())
		}
		return nil
	}
}

func checkFirstPartyStylesheet(path string, source []byte) error {
	parser := css.NewParser(parse.NewInput(bytes.NewReader(source)), false)
	layer := ""
	inPrint := false
	frames := []cssLayerFrame{}
	lastOffset := 0
	for {
		grammar, _, _ := parser.Next()
		offset := parser.Offset()
		if offset < lastOffset || offset > len(source) {
			offset = lastOffset
		}
		segment := string(source[lastOffset:offset])
		lastOffset = offset
		switch grammar {
		case css.BeginAtRuleGrammar:
			frames = append(frames, cssLayerFrame{layer: layer, print: inPrint})
			name, params := cssAtRule(segment)
			if name == "layer" {
				parts := strings.Fields(params)
				if len(parts) == 0 {
					return errors.New(path + ": @layer block has no layer name")
				}
				layer = parts[0]
			}
			if name == "media" && strings.Contains(strings.ToLower(params), "print") {
				inPrint = true
			}
		case css.EndAtRuleGrammar:
			if len(frames) > 0 {
				frame := frames[len(frames)-1]
				frames = frames[:len(frames)-1]
				layer, inPrint = frame.layer, frame.print
			}
		case css.BeginRulesetGrammar:
			if layer == "" {
				return errors.New(path + ": stylesheet contains a rule outside @layer")
			}
			selectorTokens := parser.Values()
			selector := cssTokensText(selectorTokens)
			for _, token := range selectorTokens {
				if token.TokenType == css.HashToken {
					return errors.New(path + ": ID selector is forbidden: " + selector)
				}
			}
			if layer == "components" {
				specificity := selectorSpecificity(selectorTokens)
				if specificity.ids > 0 || specificity.classes > 4 || specificity.types > 1 {
					return errors.New(path + ": component selector exceeds (0,4,1): " + selector)
				}
				if bad := foreignBareDescendant(selector); bad != "" {
					return errors.New(path + ": bare element descendant under a foreign component: " + bad)
				}
			}
		case css.DeclarationGrammar:
			if !inPrint && containsImportant(parser.Values()) {
				return errors.New(path + ": !important is allowed only inside @media print")
			}
		case css.ErrorGrammar:
			if err := parser.Err(); err != nil && !errors.Is(err, io.EOF) {
				return errors.New(path + ": invalid CSS: " + err.Error())
			}
			return nil
		}
	}
}

func cssAtRule(segment string) (string, string) {
	index := strings.LastIndex(segment, "@")
	if index < 0 {
		return "", ""
	}
	value := strings.TrimSpace(segment[index+1:])
	nameEnd := strings.IndexAny(value, " \t\r\n{")
	if nameEnd < 0 {
		return strings.ToLower(value), ""
	}
	name := strings.ToLower(value[:nameEnd])
	params := strings.TrimSpace(strings.TrimSuffix(value[nameEnd:], "{"))
	params = strings.TrimSpace(strings.TrimSuffix(params, ";"))
	return name, params
}

func cssTokensText(tokens []css.Token) string {
	var text strings.Builder
	for _, token := range tokens {
		text.Write(token.Data)
	}
	return strings.TrimSpace(text.String())
}

func containsImportant(tokens []css.Token) bool {
	var value strings.Builder
	for _, token := range tokens {
		value.Write(token.Data)
	}
	return strings.Contains(strings.ToLower(strings.ReplaceAll(value.String(), " ", "")), "!important")
}

func selectorSpecificity(tokens []css.Token) cssSpecificity {
	groups := [][]css.Token{{}}
	parentheses := 0
	for _, token := range tokens {
		if token.TokenType == css.CommaToken && parentheses == 0 {
			groups = append(groups, []css.Token{})
			continue
		}
		switch token.TokenType {
		case css.FunctionToken:
			parentheses++
		case css.RightParenthesisToken:
			parentheses--
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], token)
	}
	var maximum cssSpecificity
	for _, group := range groups {
		if score := selectorGroupSpecificity(group); score.ids > maximum.ids || score.ids == maximum.ids && (score.classes > maximum.classes || score.classes == maximum.classes && score.types > maximum.types) {
			maximum = score
		}
	}
	return maximum
}

func selectorGroupSpecificity(tokens []css.Token) cssSpecificity {
	var score cssSpecificity
	attributeDepth := 0
	for index := 0; index < len(tokens); index++ {
		token := tokens[index]
		if token.TokenType == css.LeftBracketToken {
			attributeDepth++
			score.classes++
			continue
		}
		if token.TokenType == css.RightBracketToken {
			attributeDepth--
			continue
		}
		if attributeDepth > 0 {
			continue
		}
		switch token.TokenType {
		case css.HashToken:
			score.ids++
		case css.DelimToken:
			if string(token.Data) == "." {
				score.classes++
			}
		case css.ColonToken:
			if index+1 < len(tokens) && tokens[index+1].TokenType == css.ColonToken {
				score.types++
				index++
				continue
			}
			if index+1 < len(tokens) && tokens[index+1].TokenType == css.FunctionToken {
				function := strings.ToLower(strings.TrimSuffix(string(tokens[index+1].Data), "("))
				if function == "where" || function == "not" || function == "is" || function == "has" {
					continue
				}
			}
			score.classes++
		case css.IdentToken:
			if index > 0 && (tokens[index-1].TokenType == css.DelimToken || tokens[index-1].TokenType == css.ColonToken || tokens[index-1].TokenType == css.FunctionToken) {
				continue
			}
			score.types++
		}
	}
	return score
}

func foreignBareDescendant(selector string) string {
	allowed := map[string]map[string]bool{
		".info-list":     {"dt": true, "dd": true},
		".data-table":    {"th": true, "td": true},
		".data-table-sm": {"th": true, "td": true},
		".stats-grid":    {"dd": true},
		".toggle":        {"input": true, "label": true},
		".check":         {"input": true, "label": true},
	}
	for _, group := range strings.Split(selector, ",") {
		parts := strings.Fields(group)
		for index := 1; index < len(parts); index++ {
			part := strings.Trim(parts[index], ">+~")
			if part == "" || strings.ContainsAny(part, ".#[:*") {
				continue
			}
			parent := strings.Trim(parts[index-1], ">+~")
			if !allowed[parent][part] {
				return group
			}
		}
	}
	return ""
}
