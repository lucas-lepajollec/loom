package nativeagent

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type Field struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Choices  []string `json:"choices,omitempty"`
	Other    bool     `json:"other,omitempty"`
	Secret   bool     `json:"secret,omitempty"`
	Required bool     `json:"required,omitempty"`
	Multiple bool     `json:"multiple,omitempty"`
	Type     string   `json:"type,omitempty"`
}

func userFields(rows any, claude bool) []Field {
	var fields []Field
	for _, row := range arr(rows) {
		v := obj(row)
		f := Field{ID: str(v["id"]), Label: str(v["question"]), Other: v["isOther"] == true, Secret: v["isSecret"] == true, Required: true, Multiple: v["multiSelect"] == true}
		if claude {
			f.ID = f.Label
			f.Other = true
		}
		if f.ID == "" {
			continue
		}
		for _, opt := range arr(v["options"]) {
			if label := str(obj(opt)["label"]); label != "" {
				f.Choices = append(f.Choices, label)
			}
		}
		fields = append(fields, f)
	}
	return fields
}
func formFields(schema frame) ([]Field, bool) {
	required := map[string]bool{}
	for _, v := range arr(schema["required"]) {
		required[str(v)] = true
	}
	var fields []Field
	for name, value := range obj(schema["properties"]) {
		prop := obj(value)
		f := Field{ID: name, Label: str(prop["title"]), Type: str(prop["type"]), Required: required[name]}
		if f.Label == "" {
			f.Label = name
		}
		switch f.Type {
		case "boolean":
			f.Choices = []string{"true", "false"}
		case "integer", "number", "string":
			for _, v := range arr(prop["enum"]) {
				if text, ok := v.(string); ok {
					f.Choices = append(f.Choices, text)
				}
			}
		default:
			return nil, false
		}
		fields = append(fields, f)
	}
	return fields, true
}
func validateFields(fields []Field, values map[string][]string) (map[string]any, error) {
	content := map[string]any{}
	for _, f := range fields {
		answers := values[f.ID]
		if len(answers) == 0 {
			if f.Required {
				return nil, errors.New("answer required")
			}
			continue
		}
		if len(answers) > 1 && !f.Multiple {
			return nil, errors.New("only one answer is allowed")
		}
		for _, a := range answers {
			if strings.TrimSpace(a) == "" || len(a) > 8192 {
				return nil, errors.New("invalid answer")
			}
			if len(f.Choices) > 0 && !f.Other {
				found := false
				for _, choice := range f.Choices {
					if choice == a {
						found = true
						break
					}
				}
				if !found {
					return nil, errors.New("unknown answer")
				}
			}
		}
		v := answers[0]
		switch f.Type {
		case "integer":
			n, e := strconv.ParseInt(v, 10, 64)
			if e != nil {
				return nil, e
			}
			content[f.ID] = n
		case "number":
			n, e := strconv.ParseFloat(v, 64)
			if e != nil {
				return nil, e
			}
			content[f.ID] = n
		case "boolean":
			content[f.ID] = v == "true"
		default:
			content[f.ID] = strings.Join(answers, ", ")
		}
	}
	for key := range values {
		if _, ok := content[key]; !ok {
			return nil, fmt.Errorf("unknown field %q", key)
		}
	}
	return content, nil
}
