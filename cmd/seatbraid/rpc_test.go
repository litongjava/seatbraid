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
	return rpcTestServerWithStatus(t, "dev", "123", handler)
}

func rpcTestServerWithStatus(t *testing.T, network, height string, handler func(method, data string) (string, uint32, string)) *httptest.Server {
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
					"node_info": map[string]any{"network": network},
					"sync_info": map[string]any{"latest_block_height": height},
				},
			})
		case "abci_query":
			params, _ := req.Params.(map[string]any)
			dataEncoded, _ := params["data"].(string)
			raw, _ := base64.StdEncoding.DecodeString(dataEncoded)
			value, code, log := handler(req.Method, string(raw))
			responseHeight, _ := params["height"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result": map[string]any{
					"response": map[string]any{
						"code":   code,
						"log":    log,
						"value":  base64.StdEncoding.EncodeToString([]byte(value)),
						"height": responseHeight,
					},
				},
			})
		case "tx":
			t.Errorf("unexpected tx query")
		default:
			t.Errorf("unexpected method %q", req.Method)
		}
	}))
}

func testClient(t *testing.T, url string) *rpcClient {
	t.Helper()
	c, err := newRPCClient(url, "dev")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLatestHeight(t *testing.T) {
	srv := rpcTestServer(t, func(method, data string) (string, uint32, string) {
		return "", 0, ""
	})
	defer srv.Close()
	h, err := testClient(t, srv.URL).latestHeight()
	if err != nil {
		t.Fatal(err)
	}
	if h != 123 {
		t.Fatalf("height = %d", h)
	}
}

func TestStatusRejectsWrongChainAndZeroHeight(t *testing.T) {
	wrong := rpcTestServerWithStatus(t, "other-1", "123", func(method, data string) (string, uint32, string) {
		return "", 0, ""
	})
	defer wrong.Close()
	if _, err := testClient(t, wrong.URL).latestHeight(); err == nil || !strings.Contains(err.Error(), "chain ID") {
		t.Fatalf("wrong chain error = %v", err)
	}

	zero := rpcTestServerWithStatus(t, "dev", "0", func(method, data string) (string, uint32, string) {
		return "", 0, ""
	})
	defer zero.Close()
	if _, err := testClient(t, zero.URL).latestHeight(); err == nil || !strings.Contains(err.Error(), "positive") {
		t.Fatalf("zero height error = %v", err)
	}
}

func TestNormalizeRPC(t *testing.T) {
	cases := map[string]string{
		"https://rpc.onyx.testnets.gno.land:443":  "https://rpc.onyx.testnets.gno.land:443",
		"https://rpc.example.com:8443/custom/rpc": "https://rpc.example.com:8443/custom/rpc",
		"rpc.example.com:443":                     "http://rpc.example.com:443",
		"http://127.0.0.1:26657/":                 "http://127.0.0.1:26657",
	}
	for in, want := range cases {
		got, err := normalizeRPC(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got != want {
			t.Fatalf("normalizeRPC(%q) = %q, want %q", in, got, want)
		}
	}
	for _, in := range []string{"", "ftp://example.com", "https:///path", "https://user:pass@example.com", "https://example.com/rpc?x=1"} {
		if _, err := normalizeRPC(in); err == nil {
			t.Fatalf("normalizeRPC(%q) did not fail", in)
		}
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
	c := testClient(t, srv.URL)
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
	if _, err := c.queryEval(0, "gno.land/r/x.Header()"); err == nil {
		t.Fatal("zero height query did not fail")
	}
}

func TestQueryEvalRejectsContradictoryResponseHeight(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"result": map[string]any{
				"response": map[string]any{
					"code":   0,
					"value":  base64.StdEncoding.EncodeToString([]byte("value")),
					"height": "124",
				},
			},
		})
	}))
	defer srv.Close()
	if _, err := testClient(t, srv.URL).queryEval(123, "gno.land/r/x.Header()"); err == nil || !strings.Contains(err.Error(), "requested 123") {
		t.Fatalf("contradictory height error = %v", err)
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
	got, err := testClient(t, srv.URL).queryEval(123, "gno.land/r/x.Header()")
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
	h, gotRows, err := fetchExchangeAt(testClient(t, srv.URL), defaultRealm, testHost, "print-fair", 123)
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

func TestFetchExchangeRejectsIdentityMismatch(t *testing.T) {
	header := "seatbraid/v1|" + testBo + "|print-fair|Print Fair|130|2|false|0"
	rows := []string{
		"seatbraid/v1|1|" + testAda + "|Printmaking||0|0|0",
		"seatbraid/v1|2|" + testBo + "|Ceramics||0|0|0",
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
	if _, _, err := fetchExchangeAt(testClient(t, srv.URL), defaultRealm, testHost, "print-fair", 123); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("identity mismatch error = %v", err)
	}
}

func TestQueryTx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.Method != "tx" {
			t.Fatalf("method = %s", req.Method)
		}
		params, _ := req.Params.(map[string]any)
		if params["hash"] != "aGFzaA==" {
			t.Fatalf("hash = %v", params["hash"])
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"result": map[string]any{
				"height":    130,
				"tx_result": map[string]any{"code": 0, "log": ""},
			},
		})
	}))
	defer srv.Close()
	height, code, logText, err := testClient(t, srv.URL).queryTx("aGFzaA==")
	if err != nil {
		t.Fatal(err)
	}
	if height != 130 || code != 0 || logText != "" {
		t.Fatalf("tx = %d %d %q", height, code, logText)
	}
}
