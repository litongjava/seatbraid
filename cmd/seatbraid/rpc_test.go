package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func rpcTestServer(t *testing.T, handler func(method, data string) (string, uint32, string)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch req.Method {
		case "status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result": map[string]any{
					"sync_info": map[string]any{"latest_block_height": "123"},
				},
			})
		case "abci_query":
			params, _ := req.Params.(map[string]any)
			dataEncoded, _ := params["data"].(string)
			raw, _ := base64.StdEncoding.DecodeString(dataEncoded)
			value, code, log := handler(req.Method, string(raw))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result": map[string]any{
					"response": map[string]any{
						"code":   code,
						"log":    log,
						"value":  base64.StdEncoding.EncodeToString([]byte(value)),
						"height": "123",
					},
				},
			})
		default:
			t.Errorf("unexpected method %q", req.Method)
		}
	}))
}

func TestLatestHeight(t *testing.T) {
	srv := rpcTestServer(t, func(method, data string) (string, uint32, string) {
		return "", 0, ""
	})
	defer srv.Close()
	c := newRPCClient(srv.URL)
	h, err := c.latestHeight()
	if err != nil {
		t.Fatal(err)
	}
	if h != 123 {
		t.Fatalf("height = %d", h)
	}
}

func TestQueryEvalRawAndQuoted(t *testing.T) {
	srv := rpcTestServer(t, func(method, data string) (string, uint32, string) {
		switch {
		case strings.Contains(data, "Header("):
			return "seatbraid/v1|" + testHost + "|print-fair|Print Fair|130|4|false|0", 0, ""
		case strings.Contains(data, "Quoted("):
			return strconv.Quote("hello world"), 0, ""
		default:
			return "", 1, "boom"
		}
	})
	defer srv.Close()
	c := newRPCClient(srv.URL)
	got, err := c.queryEval(123, "gno.land/r/x.Header(address(\""+testHost+"\"),\"print-fair\")")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "seatbraid/v1|") {
		t.Fatalf("got %q", got)
	}
	got, err = c.queryEval(123, "gno.land/r/x.Quoted()")
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello world" {
		t.Fatalf("quoted got %q", got)
	}
	if _, err := c.queryEval(123, "gno.land/r/x.Fail()"); err == nil {
		t.Fatal("error response did not fail")
	}
}

func TestParseQevalValue(t *testing.T) {
	cases := map[string]string{
		`("hello world" string)`:    "hello world",
		`("line\nbreak" string)`:    "line\nbreak",
		`"quoted"`:                  "quoted",
		`plain`:                     "plain",
		`("seatbraid/v1|x" string)`: "seatbraid/v1|x",
	}
	for raw, want := range cases {
		if got := parseQevalValue(raw); got != want {
			t.Fatalf("parseQevalValue(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestQueryEvalResponseBase(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.Method != "abci_query" {
			t.Fatalf("method = %s", req.Method)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"result": map[string]any{
				"response": map[string]any{
					"ResponseBase": map[string]any{
						"Error": nil,
						"Data":  base64.StdEncoding.EncodeToString([]byte(`("hello from gnodev" string)`)),
						"Log":   "",
					},
				},
			},
		})
	}))
	defer srv.Close()
	c := newRPCClient(srv.URL)
	got, err := c.queryEval(123, "gno.land/r/x.Header()")
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello from gnodev" {
		t.Fatalf("got %q", got)
	}
}

func TestFetchExchangeAt(t *testing.T) {
	header := "seatbraid/v1|" + testHost + "|print-fair|Print Fair|130|4|true|1"
	rows := []string{
		"seatbraid/v1|1|" + testAda + "|Printmaking|2,3|1|2|1",
		"seatbraid/v1|2|" + testBo + "|Ceramics|3|1|3|1",
		"seatbraid/v1|3|" + testCy + "|Bookbinding|1|1|1|1",
		"seatbraid/v1|4|" + testDan + "|Photography||0|4|1",
	}
	srv := rpcTestServer(t, func(method, data string) (string, uint32, string) {
		if strings.Contains(data, ".Header(") {
			return header, 0, ""
		}
		for i, row := range rows {
			if strings.Contains(data, "uint8("+strconv.Itoa(i+1)+")") {
				return row, 0, ""
			}
		}
		return "", 1, "missing"
	})
	defer srv.Close()
	c := newRPCClient(srv.URL)
	h, gotRows, err := fetchExchangeAt(c, defaultRealm, testHost, "print-fair", 123)
	if err != nil {
		t.Fatal(err)
	}
	if h.SeatCount != 4 || !h.Settled || len(gotRows) != 4 {
		t.Fatalf("header = %+v rows = %d", h, len(gotRows))
	}
	if _, moved, err := verifyAllocation(h, gotRows); err != nil || moved != 3 {
		t.Fatalf("verify moved = %d err = %v", moved, err)
	}
}
