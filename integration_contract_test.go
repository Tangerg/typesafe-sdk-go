//go:build integration

package typesafe_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	typesafe "github.com/Tangerg/typesafe-sdk-go"
)

func TestLiveDocumentedLimits(t *testing.T) {
	client := liveClient(t, nil)
	choice := func(count int) typesafe.Question {
		criteria := make(typesafe.ChoiceCriteria, count)
		for i := range count {
			criteria[fmt.Sprintf("option-%d", i)] = nil
		}
		return &typesafe.ChoiceQuestion{Instructions: "Which option?", Criteria: criteria}
	}
	score := func(count int) typesafe.Question {
		criteria := make(typesafe.ScoreCriteria, count)
		for i := range count {
			criteria[i] = fmt.Sprintf("level %d", i)
		}
		return &typesafe.ScoreQuestion{Instructions: "How severe?", Criteria: criteria}
	}
	tests := []struct {
		name      string
		questions typesafe.Questions
		status    int
	}{
		{"empty questions", typesafe.Questions{}, 422},
		{"null question", typesafe.Questions{"q": nil}, 422},
		{"empty question name", typesafe.Questions{"": &typesafe.NoulQuestion{Instructions: "?"}}, 400},
		{"no choice labels", typesafe.Questions{"q": choice(0)}, 400},
		{"one choice label", typesafe.Questions{"q": choice(1)}, 200},
		{"255 choice labels", typesafe.Questions{"q": choice(255)}, 200},
		{"256 choice labels", typesafe.Questions{"q": choice(256)}, 400},
		{"no score levels", typesafe.Questions{"q": score(0)}, 422},
		{"one score level", typesafe.Questions{"q": score(1)}, 200},
		{"ten score levels", typesafe.Questions{"q": score(10)}, 200},
		{"eleven score levels", typesafe.Questions{"q": score(11)}, 400},
		{"null score level", typesafe.Questions{"q": &typesafe.ScoreQuestion{Criteria: typesafe.ScoreCriteria{nil, "high"}}}, 422},
		{"empty score description", typesafe.Questions{"q": &typesafe.ScoreQuestion{Criteria: typesafe.ScoreCriteria{"", "high"}}}, 200},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assertLiveRequest(t, client, &typesafe.SystemOneRequest{
				State: "option-7", Questions: test.questions,
			}, test.status)
		})
	}
}

func TestLiveEntryValidation(t *testing.T) {
	client := liveClient(t, nil)
	entries := []struct {
		name  string
		value typesafe.Entry
		valid bool
	}{
		{"text", "description", true},
		{"object", map[string]any{"description": "yes", "nested": []any{1, true, nil}}, true},
		{"array", []any{"description", 1, true, nil}, true},
		{"number", 1, false},
		{"boolean", true, false},
	}
	for _, entry := range entries {
		for _, field := range []string{"state", "instructions", "noul true", "noul false", "choice", "score"} {
			t.Run(field+"/"+entry.name, func(t *testing.T) {
				question := &typesafe.NoulQuestion{Instructions: "Is the state text?"}
				request := &typesafe.SystemOneRequest{State: "s", Questions: typesafe.Questions{"q": question}}
				switch field {
				case "state":
					request.State = entry.value
				case "instructions":
					question.Instructions = entry.value
				case "noul true":
					question.Criteria = &typesafe.NoulCriteria{True: entry.value}
				case "noul false":
					question.Criteria = &typesafe.NoulCriteria{False: entry.value}
				case "choice":
					request.Questions["q"] = &typesafe.ChoiceQuestion{Criteria: typesafe.ChoiceCriteria{"a": entry.value}}
				case "score":
					request.Questions["q"] = &typesafe.ScoreQuestion{Criteria: typesafe.ScoreCriteria{entry.value}}
				}
				status := http.StatusOK
				if !entry.valid {
					status = http.StatusUnprocessableEntity
				}
				assertLiveRequest(t, client, request, status)
			})
		}
	}
	for _, entry := range []typesafe.Entry{nil, "", map[string]any{}, []any{}} {
		name := string(mustJSON(entry))
		t.Run("noul instructions/"+name, func(t *testing.T) {
			assertLiveRequest(t, client, &typesafe.SystemOneRequest{State: "s", Questions: noulQuestion(entry)}, http.StatusBadRequest)
		})
		t.Run("noul criteria/"+name, func(t *testing.T) {
			status := http.StatusOK
			if entry == nil {
				status = http.StatusBadRequest
			}
			assertLiveRequest(t, client, &typesafe.SystemOneRequest{State: "s", Questions: typesafe.Questions{
				"q": &typesafe.NoulQuestion{Criteria: &typesafe.NoulCriteria{True: entry}},
			}}, status)
		})
	}
	t.Run("null state", func(t *testing.T) {
		assertLiveRequest(t, client, &typesafe.SystemOneRequest{Questions: noulQuestion("?")}, http.StatusUnprocessableEntity)
	})
}

func TestLiveStructuredCriteriaNumbers(t *testing.T) {
	client := liveClient(t, nil)
	description := map[string]any{
		"description": "the only outcome",
		"record_id":   json.Number("9007199254740993"),
		"examples":    []any{json.Number("123456789012345678901234567890")},
	}
	result, err := client.SystemOne(liveContext(t), &typesafe.SystemOneRequest{
		State: "anything", Questions: typesafe.Questions{
			"q": &typesafe.ScoreQuestion{Criteria: typesafe.ScoreCriteria{description}},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := result.Answers.Score("q")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(mustJSON(answer.Legend[0])), string(mustJSON(description)); got != want {
		t.Fatalf("structured legend changed: %s, want %s (request %s)", got, want, result.Meta.RequestID)
	}
	t.Logf("structured integer descriptions survived the live round trip (request %s)", result.Meta.RequestID)
}

// Invalid requests bypass MarshalJSON so the live service can contradict local
// validation. A 401, 429, or 5xx is a test failure, not evidence of a grammar rule.
func assertLiveRequest(t *testing.T, client *typesafe.Client, request *typesafe.SystemOneRequest, status int) {
	t.Helper()
	request.Model = client.DefaultModel()
	err := request.Validate()
	if status == http.StatusOK {
		if err != nil {
			t.Fatalf("valid request rejected locally: %v", err)
		}
		result, callErr := client.SystemOne(liveContext(t), request, nil)
		if callErr != nil {
			t.Fatalf("valid request rejected by service: %v", callErr)
		}
		if len(result.Answers) != len(request.Questions) {
			t.Fatalf("got %d answers for %d questions", len(result.Answers), len(request.Questions))
		}
		for name, question := range request.Questions {
			answer, ok := result.Answers[name]
			if !ok || answer.AnswerType() != question.QuestionType() {
				t.Errorf("answer %q = %T, want %s", name, answer, question.QuestionType())
				continue
			}
			assertLiveAnswer(t, question, answer)
		}
		return
	}
	if err == nil {
		t.Error("local validation accepted a request the service refuses")
	}
	type wireRequest typesafe.SystemOneRequest
	raw, encodeErr := json.Marshal((*wireRequest)(request))
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}
	got, body := rawPost(t, string(raw))
	if got != status {
		t.Fatalf("service status = %d, want %d: %s", got, status, body)
	}
	var failure struct {
		Detail json.RawMessage `json:"detail"`
	}
	if decodeErr := json.Unmarshal([]byte(body), &failure); decodeErr != nil || len(failure.Detail) == 0 {
		t.Fatalf("missing validation detail: %s", body)
	}
}

func assertLiveAnswer(t *testing.T, question typesafe.Question, answer typesafe.Answer) {
	t.Helper()
	switch q := question.(type) {
	case *typesafe.NoulQuestion:
		a := answer.(*typesafe.NoulAnswer)
		if a.Noul < 0 || a.Noul > 1 {
			t.Errorf("noul = %v, want a probability", a.Noul)
		}
	case *typesafe.ChoiceQuestion:
		a := answer.(*typesafe.ChoiceAnswer)
		if len(a.Probabilities) != len(q.Criteria) {
			t.Errorf("got %d probabilities for %d labels", len(a.Probabilities), len(q.Criteria))
		}
		if _, offered := q.Criteria[a.Choice]; !offered {
			t.Errorf("choice %q was not offered", a.Choice)
		}
		assertDistribution(t, "choice", a.Probabilities)
	case *typesafe.ScoreQuestion:
		a := answer.(*typesafe.ScoreAnswer)
		if len(a.Legend) != len(q.Criteria) || len(a.Probabilities) != len(q.Criteria) {
			t.Errorf("got %d legend entries and %d probabilities for %d levels", len(a.Legend), len(a.Probabilities), len(q.Criteria))
		}
		for level, description := range q.Criteria {
			if got, ok := a.Legend[level]; !ok || !jsonEqual(got, description) {
				t.Errorf("legend[%d] = %v, want %v", level, got, description)
			}
		}
		if a.Score < 0 || a.Score > float64(len(q.Criteria)-1) {
			t.Errorf("score = %v, want it within the offered rubric", a.Score)
		}
		assertDistribution(t, "score", a.Probabilities)
	}
}
