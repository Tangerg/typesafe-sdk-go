package typesafe_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	typesafe "github.com/Tangerg/typesafe-sdk-go"
)

func TestScoreLegendPreservesJSONNumbers(t *testing.T) {
	const raw = `{"type":"score","score":0,"confidence":1,"legend":{"0":{"id":9007199254740993,"amount":1e1000}},"probabilities":{"0":1}}`
	tests := map[string]func(*testing.T) *typesafe.ScoreAnswer{
		"concrete answer": func(t *testing.T) *typesafe.ScoreAnswer {
			t.Helper()
			var answer typesafe.ScoreAnswer
			if err := json.Unmarshal([]byte(raw), &answer); err != nil {
				t.Fatal(err)
			}
			return &answer
		},
		"answer collection": func(t *testing.T) *typesafe.ScoreAnswer {
			t.Helper()
			answer, err := decodeAnswers(t, `{"q":`+raw+`}`).Score("q")
			if err != nil {
				t.Fatal(err)
			}
			return answer
		},
		"HTTP response": func(t *testing.T) *typesafe.ScoreAnswer {
			t.Helper()
			client, _ := newTestClient(t, func(int, recordedRequest) (*http.Response, error) {
				return rawResponse(http.StatusOK, []byte(`{"answers":{"q":`+raw+`}}`), "application/json", nil), nil
			}, nil)
			result, err := client.SystemOne(t.Context(), &typesafe.SystemOneRequest{
				State: "s", Questions: typesafe.Questions{"q": &typesafe.ScoreQuestion{Criteria: typesafe.ScoreCriteria{"only"}}},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			answer, err := result.Answers.Score("q")
			if err != nil {
				t.Fatal(err)
			}
			return answer
		},
	}
	for name, read := range tests {
		t.Run(name, func(t *testing.T) {
			answer := read(t)
			legend := answer.Legend[0].(map[string]any)
			for field, want := range map[string]string{"id": "9007199254740993", "amount": "1e1000"} {
				if got, ok := legend[field].(json.Number); !ok || got.String() != want {
					t.Errorf("legend[%q] = %v (%T), want json.Number(%q)", field, legend[field], legend[field], want)
				}
			}
			encoded := string(mustJSON(answer))
			if !strings.Contains(encoded, `"id":9007199254740993`) || !strings.Contains(encoded, `"amount":1e1000`) {
				t.Fatalf("round trip changed the legend: %s", encoded)
			}
		})
	}
}

func TestConcreteAnswersEnforceTheirWireContract(t *testing.T) {
	for _, test := range []struct {
		name string
		raw  string
		out  any
	}{
		{name: "missing noul", raw: `{"type":"noul"}`, out: new(typesafe.NoulAnswer)},
		{name: "null noul", raw: `{"type":"noul","noul":null}`, out: new(typesafe.NoulAnswer)},
		{name: "wrong discriminant", raw: `{"type":"choice","noul":0.5}`, out: new(typesafe.NoulAnswer)},
		{name: "missing confidence", raw: `{"type":"choice","choice":"a","probabilities":{"a":1}}`, out: new(typesafe.ChoiceAnswer)},
		{name: "missing score", raw: `{"type":"score","confidence":1,"legend":{"0":"only"},"probabilities":{"0":1}}`, out: new(typesafe.ScoreAnswer)},
		{name: "null answer", raw: `null`, out: new(typesafe.ScoreAnswer)},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := json.Unmarshal([]byte(test.raw), test.out); err == nil {
				t.Fatal("malformed answer became a usable concrete value")
			}
		})
	}
}

func TestAnswerDecodingDoesNotPartiallyReplaceValues(t *testing.T) {
	answer := typesafe.ChoiceAnswer{Choice: "old", Confidence: 1, Probabilities: map[string]float64{"old": 1}}
	before := string(mustJSON(&answer))
	err := json.Unmarshal([]byte(`{"type":"choice","choice":"new","confidence":"bad","probabilities":{"new":1}}`), &answer)
	if err == nil {
		t.Fatal("invalid confidence was accepted")
	}
	if got := string(mustJSON(&answer)); got != before {
		t.Fatalf("failed decoding replaced part of the answer: %s", got)
	}
}

func TestUnknownAnswerTypeFollowsRaw(t *testing.T) {
	answers := decodeAnswers(t, `{"q":{"type":"future","value":1}}`)
	answer := answers["q"].(*typesafe.UnknownAnswer)
	answer.Raw = json.RawMessage(`{"type":"newer","value":2}`)
	if answer.AnswerType() != "newer" {
		t.Fatal("the answer type disagrees with the JSON it sends")
	}
	var decoded typesafe.UnknownAnswer
	if err := json.Unmarshal(mustJSON(answer), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.AnswerType() != answer.AnswerType() || string(decoded.Raw) != string(answer.Raw) {
		t.Fatal("standalone unknown answer lost its payload")
	}
}

func TestAPIErrorBodyPreservesJSONNumbers(t *testing.T) {
	client, _ := newTestClient(t, func(int, recordedRequest) (*http.Response, error) {
		return rawResponse(http.StatusBadRequest, []byte(`{"detail":{"id":9007199254740993,"amount":1e1000}}`), "application/json", nil), nil
	}, nil)
	_, err := client.ListModels(t.Context(), nil)
	var apiErr *typesafe.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error = %v, want an APIError", err)
	}
	body := apiErr.Body
	if _, ok := body.(map[string]any); !ok {
		t.Fatalf("a JSON error became %T", body)
	}
	if got := string(mustJSON(body)); got != `{"detail":{"amount":1e1000,"id":9007199254740993}}` {
		t.Fatalf("error body changed: %s", got)
	}
}

func TestUnknownAnswerRejectsMalformedRaw(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{}`, `{"type":null}`, `{"type":""}`, `{"type":5}`, `{"type":"future"} {}`} {
		t.Run(raw, func(t *testing.T) {
			answer := &typesafe.UnknownAnswer{Raw: json.RawMessage(raw)}
			if _, err := json.Marshal(answer); err == nil {
				t.Fatal("malformed raw answer was encoded")
			}
			var decoded typesafe.UnknownAnswer
			if err := json.Unmarshal([]byte(raw), &decoded); err == nil {
				t.Fatal("malformed raw answer was decoded")
			}
		})
	}
}

func TestResponseDecoderRequiresOneCompleteJSONValue(t *testing.T) {
	for _, suffix := range []string{` {}`, ` null`, ` trailing`, ` {`} {
		t.Run(suffix, func(t *testing.T) {
			client, rec := newTestClient(t, func(int, recordedRequest) (*http.Response, error) {
				return rawResponse(http.StatusOK, []byte(`{"models":[]}`+suffix), "application/json", nil), nil
			}, nil)
			if _, err := client.ListModels(t.Context(), nil); err == nil {
				t.Fatal("a valid prefix of an invalid response was accepted")
			}
			if len(rec.Requests()) != 1 {
				t.Fatal("decoding an invalid response caused a retry")
			}
		})
	}
	client, _ := newTestClient(t, func(int, recordedRequest) (*http.Response, error) {
		return rawResponse(http.StatusOK, []byte("{\"models\":[]} \n\t"), "application/json", nil), nil
	}, nil)
	if _, err := client.ListModels(t.Context(), nil); err != nil {
		t.Fatalf("trailing whitespace was rejected: %v", err)
	}
}
