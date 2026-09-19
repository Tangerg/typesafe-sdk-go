package typesafe

import "encoding/json"

// A SystemOneRequest asks named questions about a piece of state.
type SystemOneRequest struct {
	// State is what the questions are asked about, and is required: text, a
	// JSON object, or a JSON array. The service refuses a null state, and
	// refuses one that encodes as a number or a boolean.
	//
	// An empty string, object, or array is a state; nil is not.
	State Entry `json:"state"`
	// Questions are the questions to answer, keyed by the names their answers
	// come back under. At least one is required.
	Questions Questions `json:"questions"`
	// Model overrides the client's default model for this request.
	Model string `json:"model"`
	// Extra carries additional top-level request properties, for using a
	// service feature this SDK does not model yet. Its keys are merged into the
	// request body and may not collide with the fields above.
	Extra map[string]any `json:"-"`
}

// Validate reports whether the request can be sent.
//
// It encodes the request and checks the same JSON rules as [Client.SystemOne],
// including Extra collisions. Call it when assembling a request separately
// from sending it. Custom JSON marshalers must be safe to call again.
func (r *SystemOneRequest) Validate() error {
	_, err := r.MarshalJSON()
	return err
}

// MarshalJSON validates the encoded request and merges [SystemOneRequest.Extra].
//
// The fields are encoded and decoded again rather than being listed here, so
// that the struct tags stay the only statement of what this request sends. A
// second list would be a second owner of that fact, and the collision check
// below would start passing keys that do collide.
func (r *SystemOneRequest) MarshalJSON() ([]byte, error) {
	if r == nil {
		return nil, errorf("a request is required")
	}
	type wire SystemOneRequest
	encoded, err := json.Marshal((*wire)(r))
	if err != nil {
		return nil, err
	}
	var decoded wireSystemOneRequest
	if err = decodeJSON(encoded, &decoded); err != nil {
		return nil, errorf("decoding request: %w", err)
	}
	if err = decoded.validate(); err != nil {
		return nil, err
	}
	if len(r.Extra) != 0 {
		return r.mergeExtra(encoded)
	}
	return encoded, nil
}

func (r *SystemOneRequest) mergeExtra(encoded []byte) ([]byte, error) {
	var merged map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &merged); err != nil {
		return nil, err
	}
	for key, value := range r.Extra {
		if _, taken := merged[key]; taken {
			return nil, errorf("Extra key %q collides with a request field", key)
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, errorf("encoding Extra key %q: %w", key, err)
		}
		merged[key] = raw
	}
	return json.Marshal(merged)
}

// This projection is decoded from the exact bytes sent, so validation cannot
// re-run a custom marshaler or mistake a typed nil for a non-null entry.
type wireSystemOneRequest struct {
	State     Entry         `json:"state"`
	Questions wireQuestions `json:"questions"`
}

func (r wireSystemOneRequest) validate() error {
	if r.State == nil {
		return errorf("State is required; the service refuses a null state")
	}
	if _, err := entrySize(r.State); err != nil {
		return errorf("State: %w", err)
	}
	return r.Questions.validate()
}

// A SystemOneResult holds the answers to a [SystemOneRequest].
type SystemOneResult struct {
	// Model is the model that answered, resolved from an alias such as
	// "jev-latest" to the release it names.
	Model string `json:"model"`
	// Answers holds one answer per question, under the same names.
	Answers Answers `json:"answers"`
	// Usage reports the tokens the request consumed.
	Usage Usage `json:"usage"`
	// Meta reports HTTP metadata about the response.
	Meta Meta `json:"-"`
}

func (r *SystemOneResult) validate() error {
	// An empty set of answers is a broken response, even with a 2xx status.
	if len(r.Answers) == 0 {
		return errorf("POST /v1/systemone: %s carried no answers: %s", r.Meta.describe(), r.Meta.Body)
	}
	return nil
}

// Usage reports the tokens a request consumed.
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}
