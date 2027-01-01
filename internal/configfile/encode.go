package configfile

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

func encodeNode(v reflect.Value) (*yaml.Node, error) {
	switch v.Kind() {
	case reflect.Pointer:
		return encodeNode(v.Elem())
	case reflect.String:
		return textNode(v.String()), nil
	case reflect.Bool:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(v.Bool())}, nil
	case reflect.Int:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(v.Int(), 10)}, nil
	case reflect.Slice:
		list := &yaml.Node{Kind: yaml.SequenceNode}
		for i := 0; i < v.Len(); i++ {
			item, err := encodeNode(v.Index(i))
			if err != nil {
				return nil, err
			}
			list.Content = append(list.Content, item)
		}
		if v.Len() == 0 {
			list.Style = yaml.FlowStyle
		}
		return list, nil
	case reflect.Map:
		mapping := &yaml.Node{Kind: yaml.MappingNode}
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		for _, key := range keys {
			value, err := encodeNode(v.MapIndex(key))
			if err != nil {
				return nil, err
			}
			mapping.Content = append(mapping.Content, textNode(key.String()), value)
		}
		return mapping, nil
	case reflect.Struct:
		mapping := &yaml.Node{Kind: yaml.MappingNode}
		for i := 0; i < v.NumField(); i++ {
			name, option, _ := strings.Cut(v.Type().Field(i).Tag.Get("yaml"), ",")
			field := v.Field(i)
			if option == "omitempty" && empty(field) || field.Kind() == reflect.Pointer && field.IsNil() {
				continue
			}
			value, err := encodeNode(field)
			if err != nil {
				return nil, err
			}
			if option == "inline" {
				mapping.Content = append(mapping.Content, value.Content...)
				continue
			}
			mapping.Content = append(mapping.Content, textNode(name), value)
		}
		return mapping, nil
	}
	return nil, fmt.Errorf("encode configuration: unsupported type %s", v.Type())
}

func empty(v reflect.Value) bool {
	if v.Kind() == reflect.Slice || v.Kind() == reflect.Map {
		return v.Len() == 0
	}
	return v.IsZero()
}

func textNode(text string) *yaml.Node {
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: text}
	if strings.Contains(text, "\n") {
		node.Style = yaml.LiteralStyle
	}
	if strings.HasPrefix(text, "\t") || strings.HasPrefix(text, "\n") || strings.Contains(text, "\n\t") || strings.ContainsAny(text, "\r\u0085\u2028\u2029") {
		node.Style = yaml.DoubleQuotedStyle
	}
	return node
}
