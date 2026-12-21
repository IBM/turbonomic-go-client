// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package v2

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IBM/turbonomic-go-client/api/generated"
)

func newActionsTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)

	client, err := NewClientWithHTTPClient(server.Client(), strings.TrimPrefix(server.URL, "https://"), ApiInfo{})
	if err != nil {
		t.Fatalf("NewClientWithHTTPClient() error = %v", err)
	}
	return client
}

func TestActionsListByEntity(t *testing.T) {
	const body = `[{"uuid":"1","actionType":"SCALE","actionState":"READY","currentValue":"4","newValue":"3","newEntity":{"displayName":"Standard_DS5_v2"}}]`

	var gotPath, gotMethod string
	var gotFilter generated.ActionApiInputDTO
	client := newActionsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		_ = json.NewDecoder(r.Body).Decode(&gotFilter)
		w.Header().Set("X-Next-Cursor", "next")
		_, _ = w.Write([]byte(body))
	})

	states := []generated.ActionState{generated.ActionStateREADY}
	types := []generated.ActionType{generated.ActionTypeSCALE}
	actions, cursor, err := client.Actions().ListByEntity(context.Background(), "42", generated.ActionApiInputDTO{
		ActionStateList: &states,
		ActionTypeList:  &types,
	}, nil)
	if err != nil {
		t.Fatalf("ListByEntity() error = %v", err)
	}

	if gotMethod != http.MethodPost || gotPath != "/api/v3/entities/42/actions" {
		t.Errorf("request = %s %s, want POST /api/v3/entities/42/actions", gotMethod, gotPath)
	}
	if gotFilter.ActionStateList == nil || len(*gotFilter.ActionStateList) != 1 || (*gotFilter.ActionStateList)[0] != generated.ActionStateREADY {
		t.Errorf("action state filter was not sent: %+v", gotFilter.ActionStateList)
	}
	if gotFilter.ActionTypeList == nil || len(*gotFilter.ActionTypeList) != 1 || (*gotFilter.ActionTypeList)[0] != generated.ActionTypeSCALE {
		t.Errorf("action type filter was not sent: %+v", gotFilter.ActionTypeList)
	}
	if len(actions) != 1 || actions[0].NewEntity == nil || *actions[0].NewEntity.DisplayName != "Standard_DS5_v2" {
		t.Fatalf("unexpected actions: %+v", actions)
	}
	if *actions[0].CurrentValue != "4" || *actions[0].NewValue != "3" {
		t.Errorf("unexpected values: %q -> %q", *actions[0].CurrentValue, *actions[0].NewValue)
	}
	if cursor == nil || *cursor != "next" {
		t.Errorf("cursor = %v, want next", cursor)
	}
}

func TestActionsListByEntityErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"http error", http.StatusInternalServerError, "boom", "status 500"},
		{"invalid json", http.StatusOK, "not json", "failed to decode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newActionsTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})

			_, _, err := client.Actions().ListByEntity(context.Background(), "42", generated.ActionApiInputDTO{}, nil)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ListByEntity() error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}
