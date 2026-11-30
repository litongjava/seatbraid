package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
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

func TestChainIDIsRequired(t *testing.T) {
	for _, chainID := range []string{"", "   "} {
		if _, err := newRPCClient("http://127.0.0.1:26657", chainID); err == nil || !strings.Contains(err.Error(), "chain ID") {
			t.Fatalf("chain ID %q error = %v", chainID, err)
		}
	}

	srv := rpcTestServerWithStatus(t, "dev", "123", func(method, data string) (string, uint32, string) {
		return "", 0, ""
	})
	defer srv.Close()
	client := &rpcClient{url: srv.URL, chainID: "", http: srv.Client()}
	if _, _, err := client.status(); err == nil || !strings.Contains(err.Error(), "chain ID") {
		t.Fatalf("unconfigured client error = %v", err)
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
	header := "seatbraid/v1|" + testHost + "|print-fair|Print Fair|100|4|true|1"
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
	if _, moved, err := verifyAllocation(h, gotRows, 123); err != nil || moved != 3 {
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

func txQueryServer(t *testing.T, result string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":`+result+`}`)
	}))
}

func TestQueryTxPinnedAminoResponses(t *testing.T) {
	const aminoSuccess = `{"hash":"aGFzaA==","height":"130","index":0,"tx_result":{"Error":null,"Data":null,"Events":null,"Log":"","Info":"","GasWanted":"100000000","GasUsed":"51320428"},"tx":{}}`
	const aminoRejection = `{"hash":"aGFzaA==","height":"130","index":0,"tx_result":{"Error":{"@type":"/abci.StringError","value":"out of gas"},"Data":null,"Events":null,"Log":"","Info":""},"tx":{}}`
	const nestedSuccess = `{"height":"130","tx_result":{"ResponseBase":{"Error":null,"Log":""}}}`
	const nestedRejection = `{"height":"131","tx_result":{"ResponseBase":{"Error":{"msg":"stale revision"},"Log":"guard log"}}}`
	const nestedStringError = `{"height":"131","tx_result":{"ResponseBase":{"Error":{"@type":"/abci.StringError","value":"stale revision"},"Log":""}}}`
	tests := []struct {
		name       string
		result     string
		wantHeight int64
		wantCode   uint32
		wantLog    string
		wantErr    string
	}{
		{"amino success quoted height", aminoSuccess, 130, 0, "", ""},
		{"numeric height success", `{"height":130,"tx_result":{"code":0,"log":""}}`, 130, 0, "", ""},
		{"amino StringError rejection", aminoRejection, 130, 1, "out of gas", ""},
		{"nested ResponseBase success", nestedSuccess, 130, 0, "", ""},
		{"nested ResponseBase rejection", nestedRejection, 131, 1, "stale revision", ""},
		{"nested ResponseBase StringError rejection", nestedStringError, 131, 1, "stale revision", ""},
		{"flat code rejection", `{"height":"130","tx_result":{"code":7,"log":"boom"}}`, 130, 7, "boom", ""},
		{"deliver_tx fallback", `{"height":"130","tx_result":null,"deliver_tx":{"ResponseBase":{"Error":{"@type":"/abci.StringError","value":"guard rejected"}}}}`, 130, 1, "guard rejected", ""},
		{"malformed height", `{"height":"12x","tx_result":{"Error":null}}`, 0, 0, "", "height"},
		{"missing height", `{"tx_result":{"Error":null}}`, 0, 0, "", "height"},
		{"zero height", `{"height":"0","tx_result":{"Error":null}}`, 0, 0, "", "positive"},
		{"missing delivery outcome", `{"height":"130"}`, 0, 0, "", "delivery outcome"},
		{"empty delivery object", `{"height":"130","tx_result":{}}`, 0, 0, "", "delivery outcome"},
		{"empty deliver_tx fallback", `{"height":"130","tx_result":null,"deliver_tx":{}}`, 0, 0, "", "delivery outcome"},
		{"empty nested ResponseBase", `{"height":"130","tx_result":{"ResponseBase":{}}}`, 0, 0, "", "delivery outcome"},
		{"gas-only delivery", `{"height":"130","tx_result":{"GasWanted":"100","GasUsed":"50"}}`, 0, 0, "", "delivery outcome"},
		{"null code only", `{"height":"130","tx_result":{"code":null}}`, 0, 0, "", "delivery outcome"},
		{"null Code only", `{"height":"130","tx_result":{"Code":null}}`, 0, 0, "", "delivery outcome"},
		{"null code with null Error", `{"height":"130","tx_result":{"code":null,"Error":null}}`, 130, 0, "", ""},
		{"null code with rejection", `{"height":"130","tx_result":{"code":null,"Error":"rejected"}}`, 130, 1, "rejected", ""},
		{"zero code with rejection", `{"height":"130","tx_result":{"code":0,"Error":"rejected"}}`, 130, 1, "rejected", ""},
		{"zero code with StringError rejection", `{"height":"130","tx_result":{"code":0,"Error":{"@type":"/abci.StringError","value":"rejected"}}}`, 130, 1, "rejected", ""},
		{"nested null code only", `{"height":"130","tx_result":{"ResponseBase":{"Code":null}}}`, 0, 0, "", "delivery outcome"},
		{"nested null code with null Error", `{"height":"130","tx_result":{"ResponseBase":{"Code":null,"Error":null}}}`, 130, 0, "", ""},
		{"malformed code", `{"height":"130","tx_result":{"code":true}}`, 0, 0, "", "code"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := txQueryServer(t, tc.result)
			defer srv.Close()
			height, code, logText, err := testClient(t, srv.URL).queryTx("aGFzaA==")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if height != tc.wantHeight || code != tc.wantCode {
				t.Fatalf("height = %d code = %d", height, code)
			}
			if !strings.Contains(logText, tc.wantLog) {
				t.Fatalf("log = %q, want %q", logText, tc.wantLog)
			}
		})
	}
}
