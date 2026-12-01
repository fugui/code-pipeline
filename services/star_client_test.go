package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"code-pipeline/models"
)

func TestExtractEmployeeDigits(t *testing.T) {
	tests := []struct {
		account string
		want    string
	}{
		{"x00017108", "00017108"},
		{"f00025639", "00025639"},
		{"12345678", "12345678"},
		{"short", ""},
		{"", ""},
	}
	for _, tc := range tests {
		if got := ExtractEmployeeDigits(tc.account); got != tc.want {
			t.Errorf("ExtractEmployeeDigits(%q) = %q, want %q", tc.account, got, tc.want)
		}
	}
}

func TestQueryAndFetchAllStarCommitters(t *testing.T) {
	origCfg := models.AppConfig.StarSmartSheet
	t.Cleanup(func() { models.AppConfig.StarSmartSheet = origCfg })

	var receivedHeaders []http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = append(receivedHeaders, r.Header.Clone())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)

		if strings.HasSuffix(r.URL.Path, "/2/1") {
			_ = json.NewEncoder(w).Encode(StarQueryResponse{
				Code: 200,
				Data: StarQueryData{
					PageVO: &StarPageVO{TotalRows: 3, CurPage: 1, PageSize: 2, TotalPages: 2},
					Result: []StarCommitterData{
						{ID: 1, Name: "Alice", Account: "a00010001", Role: "Committer", Type: "软件开发", Status: "normal"},
						{ID: 2, Name: "Bob", Account: "b00010002", Role: "Committer", Type: "测试开发", Status: "normal"},
					},
				},
			})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/2/2") {
			_ = json.NewEncoder(w).Encode(StarQueryResponse{
				Code: 200,
				Data: StarQueryData{
					PageVO: &StarPageVO{TotalRows: 3, CurPage: 2, PageSize: 2, TotalPages: 2},
					Result: []StarCommitterData{
						{ID: 3, Name: "Carol", Account: "c00010003", Role: "Committer", Type: "软件开发", Status: "deactive"},
					},
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	models.AppConfig.StarSmartSheet.QueryURL = server.URL + "/query/{PAGE_SIZE}/{PAGE_NUMBER}"
	models.AppConfig.StarSmartSheet.ApplicationID = "app-1"
	models.AppConfig.StarSmartSheet.BusinessID = "biz-1"
	models.AppConfig.StarSmartSheet.TableDefineID = "tbl-1"
	models.AppConfig.StarSmartSheet.PageSize = 2

	all, err := FetchAllStarCommitters(context.Background(), map[string]string{
		"Cookie": "session=abc",
	})
	if err != nil {
		t.Fatalf("FetchAllStarCommitters failed: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 committers across 2 pages, got %d", len(all))
	}
	if all[0].Account != "a00010001" || all[2].Account != "c00010003" {
		t.Fatalf("unexpected committer list: %+v", all)
	}
	if len(receivedHeaders) != 2 || receivedHeaders[0].Get("Cookie") != "session=abc" {
		t.Fatalf("expected Cookie header forwarded on all pages, got %+v", receivedHeaders)
	}
}
