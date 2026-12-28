package typesafe

import (
	"errors"
	"net/http"
)

var listModelsEndpoint = endpoint{method: http.MethodGet, path: "/v1/models"}

// A ModelCard describes one model available to the account.
type ModelCard struct {
	// Name is the identifier to put in [SystemOneRequest.Model].
	Name string `json:"name"`
	// Description is a human-readable summary of what the model is for.
	Description string `json:"description"`
	// ReleaseDate is the model's release date, as the service formats it.
	ReleaseDate string `json:"release_date"`
}

// A ModelList holds the models available to the account.
type ModelList struct {
	// Models are the available models. An account with none is answered with
	// an empty list rather than an error.
	Models []ModelCard `json:"models"`
	// Meta reports HTTP metadata about the response. Its Body holds any model
	// attribute [ModelCard] does not name, such as one added after this
	// release or one visible only to the service's own accounts.
	Meta Meta `json:"-"`
}

// Names reports the model names, which is what a caller needs to offer a
// choice or to check that the model they mean to use is one of them.
func (l *ModelList) Names() []string {
	names := make([]string, len(l.Models))
	for i, model := range l.Models {
		names[i] = model.Name
	}
	return names
}

func (l *ModelList) validate() error {
	// A null or absent list differs from an explicitly empty list.
	if l.Models == nil {
		return errors.New("carries no model list")
	}
	return nil
}
