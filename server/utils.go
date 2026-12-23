package main

import (
	"encoding/json"
	"errors"
	"github.com/mattermost/mattermost-server/v6/model"
	"net/http"
)

func contains[K comparable](arr []K, item K) bool {
	for _, v := range arr {
		if v == item {
			return true
		}
	}

	return false
}

func errorResponse(w http.ResponseWriter, err *model.AppError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(err.StatusCode)
	w.Write(model.ToJSON(err))
	return
}

// failResponse writes an error returned by the permission and placement checks.
func failResponse(w http.ResponseWriter, err error) {
	var appErr *model.AppError
	if !errors.As(err, &appErr) {
		appErr = SomethingWentWrong
	}
	errorResponse(w, appErr)
}

func apiResponse(w http.ResponseWriter, res interface{}) {
	w.Header().Set("Content-Type", "application/json")

	jsonBytes, _ := json.Marshal(map[string]interface{}{
		"data": res,
	})

	if _, errWrite := w.Write(jsonBytes); errWrite != nil {
		errorResponse(w, SomethingWentWrong)
		return
	}
}
