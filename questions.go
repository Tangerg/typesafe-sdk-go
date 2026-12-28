package typesafe

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// An Entry is a JSON value the API accepts wherever it takes free-form content:
// the state under evaluation, a question's instructions, and the description of
// an outcome.
//
// It is a string for plain text, a map or slice for structured content, and nil
// for JSON null, which leaves a noul or choice outcome undescribed. State and
// score levels must be non-null. The alias names this contract in signatures;
// validation checks the encoded shape. Numbers and booleans are allowed inside
// objects and arrays, but not as an Entry on their own.
type Entry = any

// The wire discriminants of the three question and answer types. The service
// calls a yes/no question a noul.
const (
	TypeNoul   = "noul"
	TypeChoice = "choice"
	TypeScore  = "score"
)

// A Question is one of [*NoulQuestion], [*ChoiceQuestion], or [*ScoreQuestion].
//
// The set is closed to the three question types in this package.
type Question interface {
	// QuestionType reports the wire discriminant.
	QuestionType() string
	// validate checks fields already decoded from JSON.
	validate(name string) error
}

// Questions are the questions of one request, keyed by the names their answers
// are returned under. The names are yours; the service echoes them back in
// [SystemOneResult.Answers].
//
// Each question is evaluated in parallel and in isolation against the same
// state, so questions do not see one another's answers. Keep each one atomic
// and combine them in your own code.
type Questions map[string]Question

// A NoulQuestion asks a yes/no question and is answered with the probability of
// yes, rather than with a yes or a no. See [NoulAnswer].
type NoulQuestion struct {
	// Instructions is the question. A nil Instructions is sent as null, which
	// asks the service to judge the state against Criteria alone — so a question
	// with neither is refused. Empty text, objects, and arrays also need criteria.
	Instructions Entry `json:"instructions"`
	// Criteria optionally describes what the two outcomes mean. A nil Criteria
	// is omitted.
	Criteria *NoulCriteria `json:"criteria,omitzero"`
}

// NoulCriteria describes the two outcomes of a [NoulQuestion]. Either side may
// be left nil, which omits it and leaves that outcome undescribed.
type NoulCriteria struct {
	// True describes the yes outcome.
	True Entry `json:"true,omitzero"`
	// False describes the no outcome.
	False Entry `json:"false,omitzero"`
}

// QuestionType returns [TypeNoul].
func (q *NoulQuestion) QuestionType() string { return TypeNoul }

func (q *NoulQuestion) MarshalJSON() ([]byte, error) {
	type wire NoulQuestion
	return json.Marshal(struct {
		Type string `json:"type"`
		*wire
	}{TypeNoul, (*wire)(q)})
}

func (q *NoulQuestion) validate(name string) error {
	size, err := entrySize(q.Instructions)
	if err != nil {
		return fmt.Errorf("question %q instructions: %w", name, err)
	}
	if q.Criteria != nil {
		for _, entry := range []Entry{q.Criteria.True, q.Criteria.False} {
			if _, entryErr := entrySize(entry); entryErr != nil {
				return fmt.Errorf("noul question %q criteria: %w", name, entryErr)
			}
		}
		if q.Criteria.True != nil || q.Criteria.False != nil {
			return nil
		}
	}
	if size == 0 {
		return fmt.Errorf("noul question %q has neither instructions nor criteria; one of them must say what is being asked", name)
	}
	return nil
}

// A ChoiceQuestion selects one of a set of named alternatives. See
// [ChoiceAnswer].
type ChoiceQuestion struct {
	// Instructions is the question. A nil Instructions is sent as null.
	Instructions Entry `json:"instructions"`
	// Criteria are the alternatives to select between.
	Criteria ChoiceCriteria `json:"criteria"`
}

// ChoiceCriteria maps each label a [ChoiceQuestion] may select to a description
// of what it means. A nil description leaves the label undescribed, which is
// the right choice when the label speaks for itself:
//
//	typesafe.ChoiceCriteria{"billing": nil, "technical": nil, "other": nil}
//
// A label with no description is still an alternative; only labels present here
// can be selected. The service accepts up to 255 of them.
type ChoiceCriteria map[string]Entry

// QuestionType returns [TypeChoice].
func (q *ChoiceQuestion) QuestionType() string { return TypeChoice }

func (q *ChoiceQuestion) MarshalJSON() ([]byte, error) {
	type wire ChoiceQuestion
	return json.Marshal(struct {
		Type string `json:"type"`
		*wire
	}{TypeChoice, (*wire)(q)})
}

func (q *ChoiceQuestion) validate(name string) error {
	if _, err := entrySize(q.Instructions); err != nil {
		return fmt.Errorf("question %q instructions: %w", name, err)
	}
	if len(q.Criteria) == 0 {
		return fmt.Errorf("choice question %q has no criteria; at least one label is required", name)
	}
	if len(q.Criteria) > maxChoiceCriteria {
		return fmt.Errorf("choice question %q has %d criteria; at most %d labels are allowed", name, len(q.Criteria), maxChoiceCriteria)
	}
	for _, label := range slices.Sorted(maps.Keys(q.Criteria)) {
		if _, err := entrySize(q.Criteria[label]); err != nil {
			return fmt.Errorf("choice question %q criterion %q: %w", name, label, err)
		}
	}
	return nil
}

// A ScoreQuestion rates the state against an ordered rubric. See [ScoreAnswer].
type ScoreQuestion struct {
	// Instructions is the question. A nil Instructions is sent as null.
	Instructions Entry `json:"instructions"`
	// Criteria is the rubric, which must describe at least one level.
	Criteria ScoreCriteria `json:"criteria"`
}

// ScoreCriteria is a rubric: descriptions of each level in ascending order,
// scored from zero by position. The service accepts one to ten non-null levels.
// A single level always scores zero. This follows the running service; the
// documentation and TypeScript SDK currently require at least two levels.
//
//	typesafe.ScoreCriteria{"can wait", "this week", "today", "right now"}
//
// scores 0 through 3. The answer's expected score may land between levels; see
// [ScoreAnswer.Score].
type ScoreCriteria []Entry

// These are the live service's limits, checked from both sides in
// TestLiveDocumentedLimits. In particular, its score minimum differs from prose.
const (
	minScoreCriteria  = 1
	maxScoreCriteria  = 10
	maxChoiceCriteria = 255
)

// QuestionType returns [TypeScore].
func (q *ScoreQuestion) QuestionType() string { return TypeScore }

func (q *ScoreQuestion) MarshalJSON() ([]byte, error) {
	type wire ScoreQuestion
	return json.Marshal(struct {
		Type string `json:"type"`
		*wire
	}{TypeScore, (*wire)(q)})
}

func (q *ScoreQuestion) validate(name string) error {
	if _, err := entrySize(q.Instructions); err != nil {
		return fmt.Errorf("question %q instructions: %w", name, err)
	}
	if len(q.Criteria) < minScoreCriteria || len(q.Criteria) > maxScoreCriteria {
		return fmt.Errorf("score question %q has %d criteria; between %d and %d levels are required", name, len(q.Criteria), minScoreCriteria, maxScoreCriteria)
	}
	for level, entry := range q.Criteria {
		if entry == nil {
			return fmt.Errorf("score question %q criterion %d is null; each level needs a description", name, level)
		}
		if _, err := entrySize(entry); err != nil {
			return fmt.Errorf("score question %q criterion %d: %w", name, level, err)
		}
	}
	return nil
}

// Validate reports whether the question set can be sent.
//
// It checks the encoded values using the same rules as [Client.SystemOne].
// Call it when questions are assembled separately from sending the request.
func (q Questions) Validate() error {
	encoded, err := json.Marshal(q)
	if err != nil {
		return errorf("encoding questions: %w", err)
	}
	var questions wireQuestions
	if decodeErr := decodeJSON(encoded, &questions); decodeErr != nil {
		return errorf("decoding questions: %w", decodeErr)
	}
	if validateErr := questions.validate(); validateErr != nil {
		return errorf("%w", validateErr)
	}
	return nil
}

// wireQuestions are [Questions] already encoded, so that selecting the concrete
// question types to validate does not encode any Entry a second time.
type wireQuestions map[string]json.RawMessage

func (q wireQuestions) validate() error {
	if len(q) == 0 {
		return errors.New("at least one question is required")
	}
	for _, name := range slices.Sorted(maps.Keys(q)) {
		if name == "" {
			return errors.New("a question name is empty")
		}
		data := q[name]
		if string(data) == "null" {
			return fmt.Errorf("question %q is nil", name)
		}
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(data, &head); err != nil {
			return fmt.Errorf("question %q: %w", name, err)
		}
		var question Question
		switch head.Type {
		case TypeNoul:
			question = new(NoulQuestion)
		case TypeChoice:
			question = new(ChoiceQuestion)
		case TypeScore:
			question = new(ScoreQuestion)
		default:
			return fmt.Errorf("question %q has unrecognized type %q", name, head.Type)
		}
		if err := decodeJSON(data, question); err != nil {
			return fmt.Errorf("question %q: %w", name, err)
		}
		if err := question.validate(name); err != nil {
			return err
		}
	}
	return nil
}

// entrySize reports the length of an entry and refuses a value the API does not
// accept as one. Only noul instructions need the length: the service treats empty
// ones as missing, while an empty criterion still counts.
func entrySize(entry Entry) (int, error) {
	switch value := entry.(type) {
	case nil:
		return 0, nil
	case string:
		return len(value), nil
	case map[string]any:
		return len(value), nil
	case []any:
		return len(value), nil
	default:
		return 0, errors.New("an entry must encode as text, an object, an array, or null")
	}
}
