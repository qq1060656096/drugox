package mvalid_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/qq1060656096/drugox/mvalid"
)

// Validate 按 validate 标签校验，不依赖 HTTP，命令行、队列消费者等入口也能用。
func ExampleValidate() {
	type createInput struct {
		Title  string `json:"title" validate:"required,max=200"`
		Status string `json:"status" validate:"omitempty,oneof=draft published"`
	}

	err := mvalid.Validate(context.Background(), createInput{Status: "archived"})
	var ve *mvalid.Error
	if errors.As(err, &ve) {
		for _, f := range ve.Fields {
			fmt.Printf("%s (%s): %s\n", f.Field, f.Rule, f.Message)
		}
	}
	fmt.Println(mvalid.Validate(context.Background(), createInput{Title: "Hello"}))
	// Output:
	// title (required): title is required
	// status (oneof): status must be one of: draft, published
	// <nil>
}
