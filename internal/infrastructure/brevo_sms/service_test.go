package brevo_sms

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"welloresto-api/internal/infrastructure/sms"
)

type stubTransport struct {
	status int
	body   string
}

func (s stubTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: s.status, Body: io.NopCloser(strings.NewReader(s.body)), Header: http.Header{}}, nil
}

func TestPostSMS_ReadsMessageIDAndSegments(t *testing.T) {
	cases := []struct {
		name string
		body string
		want sms.SendResult
	}{
		{"numeric id and smsCount", `{"reference":"ab1","messageId":1511882900176220,"smsCount":2,"usedCredits":0.7}`, sms.SendResult{MessageID: "1511882900176220", Segments: 2}},
		{"string id", `{"messageId":" 42 ","smsCount":1}`, sms.SendResult{MessageID: "42", Segments: 1}},
		{"no smsCount", `{"messageId":42}`, sms.SendResult{MessageID: "42"}},
		{"unreadable body", `not json`, sms.SendResult{}},
	}
	for _, tc := range cases {
		b := &BrevoSMS{httpClient: &http.Client{Transport: stubTransport{status: 201, body: tc.body}}}
		got, err := b.postSMS("WelloResto", "+33612345678", "hello")
		if err != nil || got != tc.want {
			t.Errorf("%s: postSMS() = (%+v, %v), want %+v", tc.name, got, err, tc.want)
		}
	}
}

func TestPostSMS_RejectedIsAnError(t *testing.T) {
	b := &BrevoSMS{httpClient: &http.Client{Transport: stubTransport{status: 400, body: `{"code":"invalid_parameter"}`}}}
	if _, err := b.postSMS("WelloResto", "+33612345678", "hello"); err == nil {
		t.Fatal("postSMS() error = nil, want the Brevo error")
	}
}
