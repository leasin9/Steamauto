package uu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

type trendTransport func(*http.Request) (*http.Response, error)

func (f trendTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTrendPages(t *testing.T) {
	for _, tc := range []struct {
		key  string
		last int
		ok   bool
	}{{"B", 1, true}, {"A", 1, false}, {"B", 0, false}} {
		page := 0
		c := NewClient(nil)
		c.httpClient.Transport = trendTransport(func(r *http.Request) (*http.Response, error) {
			page++
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if r.URL.Path != "/api/youpin/commodity-agg/inventory/trend/data" || body["pageIndex"] != float64(page) || body["forceRefresh"] != (page == 1) || body["queryType"] != float64(1) || body["pageSize"] != float64(50) {
				t.Fatal(body)
			}
			key, last := "A", 0
			if page == 2 {
				key, last = tc.key, tc.last
			}
			w := httptest.NewRecorder()
			fmt.Fprintf(w, `{"code":0,"data":{"totalCount":"80","totalPages":2,"lastPageFlag":%d,"itemsInfos":[{"templateUniqueKey":%q}]}}`, last, key)
			return w.Result(), nil
		})
		_, rows, err := c.FetchPriceTrend(context.Background(), true)
		if (err == nil) != tc.ok || page != 2 || tc.ok && len(rows) != 2 {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}
