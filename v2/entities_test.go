// Copyright (c) IBM Corporation
// SPDX-License-Identifier: Apache-2.0

package v2

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IBM/turbonomic-go-client/api/generated"
)

func newEntitiesTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)

	client, err := NewClientWithHTTPClient(server.Client(), server.Listener.Addr().String(), ApiInfo{})
	if err != nil {
		t.Fatalf("NewClientWithHTTPClient: %v", err)
	}
	return client
}

const entityBody = `{
  "uuid": "100",
  "displayName": "vm-1",
  "className": "VirtualMachine",
  "environmentType": "CLOUD",
  "state": "ACTIVE",
  "tags": {"env": ["prod", "dr"]},
  "discoveredBy": {"displayName": "azure-sub", "type": "Azure Subscription"},
  "aspects": {
    "cloudAspect": {
      "type": "CloudAspect",
      "region": {"uuid": "r1", "displayName": "azure-eastus"},
      "businessAccount": {"uuid": "ba1", "displayName": "sub"},
      "template": {"uuid": "t1", "displayName": "Standard_D2"}
    }
  }
}`

func TestEntitiesGet(t *testing.T) {
	client := newEntitiesTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/entities/100" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("include_aspects"); got != "true" {
			t.Errorf("include_aspects = %q, want true", got)
		}
		_, _ = w.Write([]byte(entityBody))
	})

	entity, err := client.Entities().Get(context.Background(), "100", true)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if entity.Uuid == nil || *entity.Uuid != "100" {
		t.Errorf("uuid = %v, want 100", entity.Uuid)
	}
	if entity.Tags == nil || len((*entity.Tags)["env"]) != 2 {
		t.Errorf("tags not decoded: %v", entity.Tags)
	}
	if entity.DiscoveredBy == nil || entity.DiscoveredBy.Type != "Azure Subscription" {
		t.Errorf("discoveredBy not decoded: %v", entity.DiscoveredBy)
	}
	ca := entity.CloudAspect
	if ca == nil || ca.Region == nil || *ca.Region.DisplayName != "azure-eastus" ||
		*ca.BusinessAccount.Uuid != "ba1" || *ca.Template.DisplayName != "Standard_D2" {
		t.Errorf("cloud aspect not decoded: %+v", ca)
	}
}

func TestEntitiesGetNotFound(t *testing.T) {
	client := newEntitiesTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	})

	_, err := client.Entities().Get(context.Background(), "missing", true)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
		t.Fatalf("expected APIError with 404, got %v", err)
	}
}

func TestEntitiesSearch(t *testing.T) {
	client := newEntitiesTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/api/v3/search" || q.Get("q") != "vm-1" || q.Get("types") != "VirtualMachine" || q.Get("cursor") != "c1" {
			t.Errorf("unexpected request %s", r.URL.String())
		}
		w.Header().Set("X-Next-Cursor", "c2")
		_, _ = w.Write([]byte("[" + entityBody + "]"))
	})

	name, cursor := "vm-1", "c1"
	types := []string{"VirtualMachine"}
	entities, next, err := client.Entities().Search(context.Background(), &generated.GetSearchResultsParams{
		Q: &name, Types: &types, Cursor: &cursor,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(entities) != 1 || entities[0].CloudAspect == nil {
		t.Fatalf("unexpected entities: %+v", entities)
	}
	if next == nil || *next != "c2" {
		t.Errorf("next cursor = %v, want c2", next)
	}
}

func TestEntitiesSearchForbidden(t *testing.T) {
	client := newEntitiesTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "denied", http.StatusForbidden)
	})

	_, _, err := client.Entities().Search(context.Background(), nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden {
		t.Fatalf("expected APIError with 403, got %v", err)
	}
}
