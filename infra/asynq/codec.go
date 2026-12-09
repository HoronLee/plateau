// Package asynq provides a thin, strongly typed distributed task queue client
// on top of hibiken/asynq, borrowing an existing infra/redis UniversalClient
// with mandatory namespace queue isolation and Protobuf/JSON dual-mode encoding.
package asynq

import (
	"encoding/json"
	"fmt"
	"reflect"

	"google.golang.org/protobuf/proto"
)

var protoMessageType = reflect.TypeFor[proto.Message]()

// MarshalPayload serializes v using binary Protobuf encoding when P implements
// proto.Message, falling back to JSON encoding for ordinary Go types.
func MarshalPayload[P any](v P) ([]byte, error) {
	if msg, ok := any(v).(proto.Message); ok {
		raw, err := proto.Marshal(msg)
		if err != nil {
			return nil, fmt.Errorf("asynq: marshal proto payload: %w", err)
		}
		return raw, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("asynq: marshal json payload: %w", err)
	}
	return raw, nil
}

// UnmarshalPayload deserializes raw into P using binary Protobuf decoding when
// P implements proto.Message, falling back to JSON decoding otherwise.
func UnmarshalPayload[P any](raw []byte) (P, error) {
	var zero P
	targetType := reflect.TypeFor[P]()
	if targetType.Implements(protoMessageType) {
		var msg proto.Message
		if targetType.Kind() == reflect.Pointer {
			msg = reflect.New(targetType.Elem()).Interface().(proto.Message)
		} else {
			msg = reflect.New(targetType).Elem().Interface().(proto.Message)
		}
		if err := proto.Unmarshal(raw, msg); err != nil {
			return zero, fmt.Errorf("asynq: unmarshal proto payload: %w", err)
		}
		return msg.(P), nil
	}
	var out P
	if err := json.Unmarshal(raw, &out); err != nil {
		return zero, fmt.Errorf("asynq: unmarshal json payload: %w", err)
	}
	return out, nil
}
