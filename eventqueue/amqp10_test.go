package main

import (
	"github.com/Azure/go-amqp"
	"testing"
)

func TestAMQPSectionsPreserveCompleteBody(t *testing.T) {
	for _, m := range []*amqp.Message{
		{Data: [][]byte{[]byte(hint[:8]), []byte(hint[8:])}},
		{Value: hint}, {Value: []byte(hint)},
	} {
		b, err := amqpBody(m)
		if err != nil || string(b) != hint {
			t.Fatal("message truncated or changed", err)
		}
	}
	for _, m := range []*amqp.Message{nil, {}, {Value: 1}, {Value: "other", Data: [][]byte{[]byte(hint)}}} {
		if _, err := amqpBody(m); err == nil {
			t.Fatal("ambiguous AMQP payload accepted")
		}
	}
}
