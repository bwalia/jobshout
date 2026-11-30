package handler

import (
	"testing"

	"github.com/go-playground/validator/v10"

	"github.com/jobshout/server/internal/model"
)

func TestValidationMessageIsReadable(t *testing.T) {
	v := validator.New()
	cases := []struct {
		req  model.RegisterRequest
		want string
	}{
		{
			model.RegisterRequest{Email: "nope", Password: "password1", FullName: "Ada", OrgName: "Ada Co"},
			"That email address doesn't look right. Check for typos or extra spaces. Use the address you check, like name@company.com.",
		},
		{
			model.RegisterRequest{Email: "a@example.com", Password: "short", FullName: "Ada", OrgName: "Ada Co"},
			"Password must be at least 8 characters. A short phrase of a few words is long enough and easy to remember.",
		},
		{
			model.RegisterRequest{Email: "a@example.com", Password: "password1", FullName: "Ada"},
			"Organization name is required. Your company or team name works well.",
		},
	}
	for _, c := range cases {
		if got := validationMessage(v.Struct(c.req)); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}
