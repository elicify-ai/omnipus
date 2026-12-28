package browser

// tool_options.go — options are strict: one that does not exist is refused by
// name, and two that exclude each other are refused, never ignored.

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// RefuseArguments refuses an option that the tool does not have and a value
// that is not one of its fixed choices, at any depth. The registry asks it
// before its general check, which has no list of what is possible. Every
// browser tool has it through the embedded browserAudit.
func (*browserAudit) RefuseArguments(tool tools.Tool, args map[string]any) *tools.ToolResult {
	name, possible, found := unknownOption(tool.Parameters(), args)
	if !found {
		return nil
	}
	return noSuchOption(tool.Name(), name, possible)
}

// noSuchOption refuses an option or a value by its name.
func noSuchOption(toolName, name string, possible []string) *tools.ToolResult {
	list := "none"
	if len(possible) > 0 {
		list = strings.Join(possible, ", ")
	}
	return tools.ErrorResult(fmt.Sprintf(
		"%s: there is no option or value %q. Possible: %s.", toolName, name, list,
	))
}

// onlyOneOf refuses a call that gives more than one of the options, and names
// the first two. options are in the order in which the message names them.
func onlyOneOf(toolName string, args map[string]any, options ...string) *tools.ToolResult {
	given := slices.DeleteFunc(slices.Clone(options), func(name string) bool {
		_, ok := args[name]
		return !ok
	})
	if len(given) < 2 {
		return nil
	}
	return optionsExclude(toolName, given[0], given[1])
}

// optionsExclude is the refusal for two options that do not go together.
func optionsExclude(toolName, first, second string) *tools.ToolResult {
	return tools.ErrorResult(fmt.Sprintf(
		"%s: %s and %s can't be used together. Nothing was done.", toolName, first, second,
	))
}

// wholeNumber reads an option that is a whole number. given is false when it is
// not there.
func wholeNumber(tool string, args map[string]any, name string) (n int, given bool, err error) {
	switch v := args[name].(type) {
	case nil:
		return 0, false, nil
	case int:
		return v, true, nil
	case float64:
		if v == math.Trunc(v) && math.Abs(v) <= math.MaxInt32 {
			return int(v), true, nil
		}
	}
	return 0, true, fmt.Errorf("%s: %s must be a whole number, got %v. Nothing was done.", tool, name, args[name])
}

// unknownOption returns the first name or fixed value in args that schema does
// not know, in alphabetical order, with what is possible in its place.
func unknownOption(schema, args map[string]any) (name string, possible []string, found bool) {
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		return "", nil, false // an object with free contents
	}
	for _, key := range slices.Sorted(maps.Keys(args)) {
		option, known := properties[key].(map[string]any)
		if !known {
			return key, slices.Sorted(maps.Keys(properties)), true
		}
		if name, possible, found := unknownValue(option, args[key]); found {
			return name, possible, true
		}
	}
	return "", nil, false
}

func unknownValue(schema map[string]any, value any) (name string, possible []string, found bool) {
	switch value := value.(type) {
	case string:
		choices := stringChoices(schema["enum"])
		if len(choices) > 0 && !slices.Contains(choices, value) {
			return value, choices, true
		}
	case map[string]any:
		return unknownOption(schema, value)
	case []any:
		items, ok := schema["items"].(map[string]any)
		if !ok {
			return "", nil, false
		}
		for _, item := range value {
			if name, possible, found := unknownValue(items, item); found {
				return name, possible, true
			}
		}
	}
	return "", nil, false
}

func stringChoices(enum any) []string {
	switch enum := enum.(type) {
	case []string:
		return enum
	case []any:
		choices := make([]string, 0, len(enum))
		for _, choice := range enum {
			if s, ok := choice.(string); ok {
				choices = append(choices, s)
			}
		}
		return choices
	}
	return nil
}
