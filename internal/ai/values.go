// SPDX-License-Identifier: GPL-3.0-or-later

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/OrbintSoft/emergup/internal/ui"
)

// ErrNotValues is the error of an answer that is not values of options.
var ErrNotValues = errors.New("the answer is not a list of values")

// errNoValues is why an answer without a list of values is not values.
var errNoValues = errors.New("it lists no values")

// The name of an option of a kernel configuration, and a value other than
// a string, as a configuration writes them: y, m, n, a decimal number or
// a hexadecimal one.
var (
	optionName = regexp.MustCompile(`^CONFIG_[A-Za-z0-9_]+$`)
	plainValue = regexp.MustCompile(`^(?:[ymn]|-?[0-9]+|0x[0-9A-Fa-f]+)$`)
)

// unsetValue is the value of an option left unset.
const unsetValue = "n"

// Setting is what the d action of the question about a kernel
// configuration needs: it asks the AI for values of its options, shows
// them, each with why, and hands them to Apply.
type Setting struct {
	// Name names the action on the question.
	Name string
	// Request gives the request for the values; the profile of the system
	// is added to it.
	Request func(ctx context.Context) Request
	// Apply shows what the values change and sets them once the user
	// confirms it, and reports whether that answered the question.
	Apply func(ctx context.Context, values []Value) (bool, error)
}

// Values are the values an AI proposes for the options of a kernel
// configuration, and its notes on what the user does by hand.
type Values struct {
	Values []Value
	Notes  string
}

// Value is a value an AI proposes for an option.
type Value struct {
	// Option names it, CONFIG_ and all.
	Option string
	// Value is as a configuration writes it: y, m, n for an option left
	// unset, a decimal or hexadecimal number, or a string in double quotes.
	Value string
	// Why says why the system needs it.
	Why string
}

// String writes the value as a configuration does, without the comment
// sign of an option left unset.
func (v Value) String() string {
	if v.Value == unsetValue {
		return v.Option + " is not set"
	}

	return v.Option + "=" + v.Value
}

// valuesObject is values as the AI writes them, the list as a pointer, to
// tell when it is missing.
type valuesObject struct {
	Values *[]valueObject `json:"values"`
	Notes  string         `json:"notes"`
}

// valueObject is a value as the AI writes it, the value as a pointer, to
// tell when it is missing.
type valueObject struct {
	Option string  `json:"option"`
	Value  *string `json:"value"`
	Why    string  `json:"why"`
}

// set returns the d action of a question, in conversation: once the user
// sends the request, the answer, values, is read and shown, and the
// values, unless there are none, handed to setting's Apply; values applied
// that answer the question end the action with ErrAnswered. An answer
// that is not values is shown as it came, and is the action's error. Once
// the AI has answered, sent says that the conversation has the question's
// material.
func (a *Assistant) set(setting *Setting, conversation *Conversation, sent *bool) Help {
	return Help{
		Action: ui.Action{Key: 'd', Name: setting.Name},
		Do: func(ctx context.Context) error {
			values, answered, err := answerOf(ctx, a, setting.Request(ctx), "the values", conversation, sent,
				ParseValues)
			if err != nil || !answered {
				return err
			}

			showValues(a.Menu.Printer, a.Backend.Name(), values)

			if len(values.Values) == 0 {
				return nil
			}

			return answeredBy(setting.Apply(ctx, values.Values))
		},
	}
}

// showValues writes with printer the values that backend, the AI named
// so, proposes, each with why, then its notes.
func showValues(printer ui.Printer, backend string, values Values) {
	if len(values.Values) == 0 {
		printer.Info(backend + " proposes no value.")
	} else {
		printer.Info("The values of " + backend + ":")

		for index, value := range values.Values {
			item(printer, index, value.String(), value.Why)
		}
	}

	notes(printer, backend, values.Notes)
}

// ParseValues returns the values answer holds: one JSON object, alone or
// in a fenced block, with a list of values, each with its option, its
// value and why, and notes; nothing else may be in it. An option is set
// once, to a value as a configuration writes it; a string has no double
// quote, backslash, ampersand or control character in it, which the
// tree's scripts/config, handing it to sed, would not set as it is. An
// error wraps ErrNotValues and says why.
func ParseValues(answer string) (Values, error) {
	decoder := json.NewDecoder(strings.NewReader(unfenced(answer)))
	decoder.DisallowUnknownFields()

	var object valuesObject

	err := decoder.Decode(&object)

	switch {
	case err != nil:
	case !atEnd(decoder):
		err = errTrailing
	case object.Values == nil:
		err = errNoValues
	}

	var values []Value
	if err == nil {
		values, err = valuesOf(*object.Values)
	}

	if err != nil {
		return Values{Values: nil, Notes: ""}, fmt.Errorf("%w: %w", ErrNotValues, err)
	}

	return Values{Values: values, Notes: object.Notes}, nil
}

// valuesOf returns the values of objects, or why they are not values.
func valuesOf(objects []valueObject) ([]Value, error) {
	values := make([]Value, 0, len(objects))
	set := map[string]bool{}

	for index, object := range objects {
		reason := invalidValue(object)
		if reason == "" && set[object.Option] {
			reason = object.Option + " has a value already"
		}

		if reason != "" {
			return nil, fmt.Errorf("value %d: %s", index+1, reason) //nolint:err113 // Says which value, and why.
		}

		set[object.Option] = true

		values = append(values, Value{Option: object.Option, Value: *object.Value, Why: object.Why})
	}

	return values, nil
}

// invalidValue returns why object is not a value of an option that the
// tree's scripts/config can set, or nothing when it is.
func invalidValue(object valueObject) string {
	switch {
	case object.Option == "":
		return "it names no option"
	case !optionName.MatchString(object.Option):
		return fmt.Sprintf("%q is no option", object.Option)
	case object.Value == nil:
		return "it gives " + object.Option + " no value"
	case strings.TrimSpace(object.Why) == "":
		return "it does not say why"
	}

	value := *object.Value
	if len(value) < len(`""`) || !strings.HasPrefix(value, `"`) || !strings.HasSuffix(value, `"`) {
		if !plainValue.MatchString(value) {
			return fmt.Sprintf("%q is no value of an option", value)
		}

		return ""
	}

	if what := unsettable(value[1 : len(value)-1]); what != "" {
		return "the string of " + object.Option + " has " + what
	}

	return ""
}

// unsettable returns what in text, a string value without its quotes,
// keeps scripts/config from setting it as it is, or nothing.
func unsettable(text string) string {
	switch {
	case strings.Contains(text, `"`):
		return "a double quote"
	case strings.Contains(text, `\`):
		return "a backslash"
	case strings.Contains(text, "&"):
		return "an ampersand"
	case strings.ContainsFunc(text, unicode.IsControl):
		return "a control character"
	}

	return ""
}
