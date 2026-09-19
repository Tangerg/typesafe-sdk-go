package typesafe_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	typesafe "github.com/Tangerg/typesafe-sdk-go"
)

func TestRequestValidationUsesJSONValues(t *testing.T) {
	tests := []struct {
		name    string
		request *typesafe.SystemOneRequest
	}{
		{"typed nil state", &typesafe.SystemOneRequest{State: (*string)(nil), Questions: noulQuestion("?")}},
		{"raw null state", &typesafe.SystemOneRequest{State: json.RawMessage(`null`), Questions: noulQuestion("?")}},
		{"scalar state", &typesafe.SystemOneRequest{State: true, Questions: noulQuestion("?")}},
		{"scalar instructions", &typesafe.SystemOneRequest{State: "s", Questions: noulQuestion(3)}},
		{"empty instructions", &typesafe.SystemOneRequest{State: "s", Questions: noulQuestion(map[string]any{})}},
		{"typed nil instructions", &typesafe.SystemOneRequest{State: "s", Questions: noulQuestion((*string)(nil))}},
		{"null criteria", &typesafe.SystemOneRequest{State: "s", Questions: typesafe.Questions{"q": &typesafe.NoulQuestion{Criteria: &typesafe.NoulCriteria{True: json.RawMessage(`null`)}}}}},
		{"null score level", &typesafe.SystemOneRequest{State: "s", Questions: typesafe.Questions{"q": &typesafe.ScoreQuestion{Criteria: typesafe.ScoreCriteria{nil, "high"}}}}},
		{"scalar choice description", &typesafe.SystemOneRequest{State: "s", Questions: typesafe.Questions{"q": &typesafe.ChoiceQuestion{Criteria: typesafe.ChoiceCriteria{"a": false}}}}},
		{"colliding extra", &typesafe.SystemOneRequest{State: "s", Questions: noulQuestion("?"), Extra: map[string]any{"state": "other"}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client, rec := newTestClient(t, always(http.StatusOK, systemOneResponse), nil)
			if err := test.request.Validate(); err == nil {
				t.Error("Validate accepted a request the service cannot consume")
			}
			if _, err := client.SystemOne(t.Context(), test.request, nil); err == nil {
				t.Error("SystemOne accepted an invalid request")
			}
			if len(rec.Requests()) != 0 {
				t.Error("validation sent a network request")
			}
		})
	}
}

func TestSingleScoreLevelIsValid(t *testing.T) {
	request := &typesafe.SystemOneRequest{State: "s", Questions: typesafe.Questions{
		"q": &typesafe.ScoreQuestion{Criteria: typesafe.ScoreCriteria{"only"}},
	}}
	if err := request.Validate(); err != nil {
		t.Fatalf("the service accepts one level: %v", err)
	}
}

func TestSystemOneRejectsNullAndEmptyAnswers(t *testing.T) {
	for _, raw := range []string{`{"answers":null}`, `{"answers":{}}`} {
		t.Run(raw, func(t *testing.T) {
			client, _ := newTestClient(t, func(int, recordedRequest) (*http.Response, error) {
				return rawResponse(http.StatusOK, []byte(raw), "application/json", http.Header{"X-Typesafe-Request-Id": {"req_empty"}}), nil
			}, nil)
			_, err := client.SystemOne(t.Context(), &typesafe.SystemOneRequest{State: "s", Questions: noulQuestion("?")}, nil)
			if err == nil || !strings.Contains(err.Error(), "req_empty") {
				t.Fatalf("error = %v, want an error identifying the empty response", err)
			}
		})
	}
}

func TestKnownAnswersRequireTheirFields(t *testing.T) {
	for _, raw := range []string{
		`{"q":{"type":"noul"}}`,
		`{"q":{"type":"noul","noul":null}}`,
		`{"q":{"type":"choice","choice":"a","probabilities":{"a":1}}}`,
		`{"q":{"type":"choice","choice":"a","confidence":1,"probabilities":null}}`,
		`{"q":{"type":"score","confidence":1,"legend":{"0":"only"},"probabilities":{"0":1}}}`,
	} {
		t.Run(raw, func(t *testing.T) {
			var answers typesafe.Answers
			if err := json.Unmarshal([]byte(raw), &answers); err == nil {
				t.Fatal("an absent required value became a usable zero value")
			}
		})
	}
}

func TestAnswerAccessorsRejectNil(t *testing.T) {
	for _, answer := range []typesafe.Answer{nil, (*typesafe.NoulAnswer)(nil), (*typesafe.ChoiceAnswer)(nil), (*typesafe.ScoreAnswer)(nil), (*typesafe.UnknownAnswer)(nil)} {
		answers := typesafe.Answers{"q": answer}
		if _, err := answers.Noul("q"); err == nil {
			t.Errorf("Noul accepted %T nil", answer)
		}
		if _, err := answers.Choice("q"); err == nil {
			t.Errorf("Choice accepted %T nil", answer)
		}
		if _, err := answers.Score("q"); err == nil {
			t.Errorf("Score accepted %T nil", answer)
		}
	}
}

func TestCancellationPreservesCategoryAndCause(t *testing.T) {
	cause := errors.New("application stopped")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	client, rec := newTestClient(t, always(http.StatusOK, map[string]any{"models": []any{}}), nil)
	_, err := client.ListModels(ctx, nil)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
		t.Fatalf("error = %v, want cancellation and its cause", err)
	}
	if len(rec.Requests()) != 0 {
		t.Error("a canceled call reached the transport")
	}
}

func TestRetryAfterOverflowIsNotADelay(t *testing.T) {
	for _, name := range []string{"Retry-After", "Retry-After-Ms"} {
		for _, value := range []string{"1e100", "9223372036854775808"} {
			header := make(http.Header)
			header.Set(name, value)
			apiErr := &typesafe.APIError{Header: header}
			if delay, ok := apiErr.RetryAfter(); ok {
				t.Errorf("%s=%s parsed as %s", name, value, delay)
			}
			policy := typesafe.DefaultRetryPolicy()
			if delay := policy.Delay(0, header, func() float64 { return 0 }); delay != 500*time.Millisecond {
				t.Errorf("%s=%s: delay = %s, want backoff", name, value, delay)
			}
		}
	}
}

func TestRetryDelayAtIntegerBoundaries(t *testing.T) {
	for _, test := range []struct {
		initial time.Duration
		cap     time.Duration
		attempt int
		want    time.Duration
	}{
		{2, 5, 1, 4},
		{2, 5, 2, 5},
		{math.MaxInt64, math.MaxInt64, 0, math.MaxInt64},
		{time.Second, math.MaxInt64, 100, math.MaxInt64},
		{0, time.Second, math.MaxInt, 0},
	} {
		policy := typesafe.DefaultRetryPolicy()
		policy.BackoffInitial, policy.BackoffMax = test.initial, test.cap
		if got := policy.Delay(test.attempt, nil, func() float64 { return 0 }); got != test.want {
			t.Errorf("Delay(initial=%s, cap=%s, attempt=%d) = %s, want %s", test.initial, test.cap, test.attempt, got, test.want)
		}
	}
}

func TestTransportTimeoutUsesTimeoutRetryPolicy(t *testing.T) {
	for _, retryTimeout := range []bool{false, true} {
		t.Run(strconv.FormatBool(retryTimeout), func(t *testing.T) {
			policy := typesafe.DefaultRetryPolicy()
			policy.MaxRetries = 1
			policy.BackoffInitial = 0
			policy.RetryConnection = !retryTimeout
			policy.RetryTimeout = retryTimeout
			client, rec := newTestClient(t, func(int, recordedRequest) (*http.Response, error) {
				return nil, os.ErrDeadlineExceeded
			}, &typesafe.ClientOptions{Retry: &policy})
			_, err := client.ListModels(t.Context(), nil)
			if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("error = %v, want the timeout category and original transport cause", err)
			}
			want := 1
			if retryTimeout {
				want++
			}
			if len(rec.Requests()) != want {
				t.Errorf("got %d attempts, want %d", len(rec.Requests()), want)
			}
		})
	}
}

func TestBaseURLRejectsNonRootsWithoutLeakingCredentials(t *testing.T) {
	clearEnv(t)
	for _, base := range []string{"ftp://example.test", "https://example.test?secret=private-key", "https://example.test#fragment", "https://example.test#", "https://user:private-key@example.test"} {
		_, err := typesafe.NewClient(&typesafe.ClientOptions{APIKey: "k", BaseURL: base})
		if err == nil {
			t.Errorf("accepted %q", base)
			continue
		}
		if strings.Contains(err.Error(), "private-key") {
			t.Error("invalid BaseURL exposed credentials in its error")
		}
	}
}

type countedEntry struct{ calls int }

func (e *countedEntry) MarshalJSON() ([]byte, error) {
	e.calls++
	if e.calls > 1 {
		return []byte(`null`), nil
	}
	return []byte(`{"large":1e1000,"precise":9007199254740993}`), nil
}

func TestValidationSendsTheBytesItChecked(t *testing.T) {
	entry := new(countedEntry)
	client, rec := newTestClient(t, always(http.StatusOK, systemOneResponse), nil)
	_, err := client.SystemOne(t.Context(), &typesafe.SystemOneRequest{State: entry, Questions: noulQuestion("?")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if entry.calls != 1 {
		t.Fatalf("encoded the entry %d times, want one", entry.calls)
	}
	if body := string(rec.Last(t).Body); !strings.Contains(body, `"state":{"large":1e1000,"precise":9007199254740993}`) {
		t.Fatalf("request changed the encoded state: %s", body)
	}
}

func TestQuestionEntriesAreEncodedOnce(t *testing.T) {
	for _, field := range []string{"noul instructions", "noul true", "noul false", "choice instructions", "choice criterion", "score instructions", "score criterion"} {
		t.Run(field, func(t *testing.T) {
			entry := new(countedEntry)
			var question typesafe.Question
			switch field {
			case "noul instructions":
				question = &typesafe.NoulQuestion{Instructions: entry}
			case "noul true":
				question = &typesafe.NoulQuestion{Criteria: &typesafe.NoulCriteria{True: entry}}
			case "noul false":
				question = &typesafe.NoulQuestion{Criteria: &typesafe.NoulCriteria{False: entry}}
			case "choice instructions":
				question = &typesafe.ChoiceQuestion{Instructions: entry, Criteria: typesafe.ChoiceCriteria{"a": nil}}
			case "choice criterion":
				question = &typesafe.ChoiceQuestion{Criteria: typesafe.ChoiceCriteria{"a": entry}}
			case "score instructions":
				question = &typesafe.ScoreQuestion{Instructions: entry, Criteria: typesafe.ScoreCriteria{"only"}}
			case "score criterion":
				question = &typesafe.ScoreQuestion{Criteria: typesafe.ScoreCriteria{entry}}
			}
			client, rec := newTestClient(t, always(http.StatusOK, systemOneResponse), nil)
			_, err := client.SystemOne(t.Context(), &typesafe.SystemOneRequest{State: "s", Questions: typesafe.Questions{"q": question}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if entry.calls != 1 {
				t.Fatalf("encoded the entry %d times, want one", entry.calls)
			}
			if body := string(rec.Last(t).Body); !strings.Contains(body, `{"large":1e1000,"precise":9007199254740993}`) {
				t.Fatalf("request changed the encoded entry: %s", body)
			}
		})
	}
}

func TestSuccessResponseLoggingRedactsHeaders(t *testing.T) {
	var logged strings.Builder
	client, _ := newTestClient(t, func(int, recordedRequest) (*http.Response, error) {
		return jsonResponse(http.StatusOK, map[string]any{"models": []any{}}, http.Header{
			"set-cookie": {"session=private-session"}, "x-api-key": {"private-api-key"}, "X-Trace": {"public-trace"},
		}), nil
	}, &typesafe.ClientOptions{Logger: debugLogger(&logged)})
	if _, err := client.ListModels(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-session", "private-api-key"} {
		if strings.Contains(logged.String(), secret) {
			t.Errorf("response log contains %q", secret)
		}
	}
	if !strings.Contains(logged.String(), "public-trace") || !strings.Contains(logged.String(), "models") {
		t.Fatal("debug logging omitted the successful response")
	}
}

func TestPerCallRetryPolicyIsASnapshot(t *testing.T) {
	policy := typesafe.DefaultRetryPolicy()
	policy.MaxRetries = 1
	policy.BackoffInitial = 0
	policy.HTTPStatuses = []int{http.StatusServiceUnavailable}
	client, rec := newTestClient(t, func(attempt int, _ recordedRequest) (*http.Response, error) {
		if attempt == 0 {
			policy.HTTPStatuses[0] = http.StatusBadRequest
			return jsonResponse(http.StatusServiceUnavailable, nil, nil), nil
		}
		return jsonResponse(http.StatusOK, map[string]any{"models": []any{}}, nil), nil
	}, nil)
	if _, err := client.ListModels(t.Context(), &typesafe.RequestOptions{Retry: &policy}); err != nil {
		t.Fatal(err)
	}
	if len(rec.Requests()) != 2 {
		t.Fatalf("got %d attempts, want the original policy's retry", len(rec.Requests()))
	}
}

func TestCancellationDuringRetryKeepsCause(t *testing.T) {
	cause := errors.New("retry no longer needed")
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	policy := typesafe.DefaultRetryPolicy()
	policy.BackoffInitial = time.Minute
	policy.BackoffMax = time.Minute
	client, rec := newTestClient(t, func(int, recordedRequest) (*http.Response, error) {
		cancel(cause)
		return jsonResponse(http.StatusServiceUnavailable, nil, nil), nil
	}, &typesafe.ClientOptions{Retry: &policy})
	_, err := client.ListModels(ctx, nil)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
		t.Fatalf("error = %v, want cancellation and custom cause", err)
	}
	if len(rec.Requests()) != 1 {
		t.Fatal("cancellation allowed another attempt")
	}
}
