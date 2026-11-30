package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type rpcClient struct {
	url  string
	http *http.Client
}

func newRPCClient(url string) *rpcClient {
	url = strings.TrimSpace(url)
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		url = "http://" + url
	}
	url = strings.TrimSuffix(url, "/")
	return &rpcClient{url: url, http: &http.Client{Timeout: 30 * time.Second}}
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

func (c *rpcClient) call(method string, params any, result any) error {
	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: 1, Method: method, Params: params})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("rpc %s: %w", method, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("rpc %s: read: %w", method, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("rpc %s: HTTP %d: %s", method, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var envelope rpcResponse
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("rpc %s: decode: %w", method, err)
	}
	if envelope.Error != nil {
		return fmt.Errorf("rpc %s: %s", method, envelope.Error.Message)
	}
	if result == nil {
		return nil
	}
	if err := json.Unmarshal(envelope.Result, result); err != nil {
		return fmt.Errorf("rpc %s: decode result: %w", method, err)
	}
	return nil
}

type statusResult struct {
	SyncInfo struct {
		LatestBlockHeight string `json:"latest_block_height"`
	} `json:"sync_info"`
}

func (c *rpcClient) latestHeight() (int64, error) {
	var res statusResult
	if err := c.call("status", map[string]any{}, &res); err != nil {
		return 0, err
	}
	h, err := strconv.ParseInt(res.SyncInfo.LatestBlockHeight, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("latest height %q: %w", res.SyncInfo.LatestBlockHeight, err)
	}
	return h, nil
}

type abciQueryError struct {
	Value string `json:"value"`
}

type abciResponseBase struct {
	Error *abciQueryError `json:"Error"`
	Data  string          `json:"Data"`
	Log   string          `json:"Log"`
}

type abciQueryResult struct {
	Response struct {
		Code         uint32            `json:"code"`
		Log          string            `json:"log"`
		Value        string            `json:"value"`
		Height       string            `json:"height"`
		ResponseBase *abciResponseBase `json:"ResponseBase"`
	} `json:"response"`
}

func parseQevalValue(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// gnodev renders one result as ("value" string).
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if strings.HasSuffix(s, " string") {
		s = strings.TrimSpace(strings.TrimSuffix(s, " string"))
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var unquoted string
		if err := json.Unmarshal([]byte(s), &unquoted); err == nil {
			return unquoted
		}
	}
	return s
}

func (c *rpcClient) queryEval(height int64, expr string) (string, error) {
	params := map[string]any{
		"path":   "vm/qeval",
		"data":   base64.StdEncoding.EncodeToString([]byte(expr)),
		"height": strconv.FormatInt(height, 10),
		"prove":  false,
	}
	var res abciQueryResult
	if err := c.call("abci_query", params, &res); err != nil {
		return "", err
	}
	code := res.Response.Code
	log := res.Response.Log
	value := res.Response.Value
	if res.Response.ResponseBase != nil {
		base := res.Response.ResponseBase
		if base.Error != nil && base.Error.Value != "" {
			return "", fmt.Errorf("qeval failed: %s", base.Error.Value)
		}
		log = base.Log
		value = base.Data
	}
	if code != 0 {
		return "", fmt.Errorf("qeval failed: code %d: %s", code, strings.TrimSpace(log))
	}
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return "", fmt.Errorf("qeval value: %w", err)
	}
	return parseQevalValue(string(raw)), nil
}

func headerExpr(realm, host, slug string) string {
	return realm + ".Header(address(" + strconv.Quote(host) + ")," + strconv.Quote(slug) + ")"
}

func seatRowExpr(realm, host, slug string, id int) string {
	return realm + ".SeatRow(address(" + strconv.Quote(host) + ")," + strconv.Quote(slug) + ",uint8(" + strconv.Itoa(id) + "))"
}

func fetchExchangeAt(c *rpcClient, realm, host, slug string, height int64) (headerRecord, []seatRecord, error) {
	headerText, err := c.queryEval(height, headerExpr(realm, host, slug))
	if err != nil {
		return headerRecord{}, nil, err
	}
	header, err := parseHeader(headerText)
	if err != nil {
		return headerRecord{}, nil, fmt.Errorf("header: %w", err)
	}
	rows := make([]seatRecord, 0, header.SeatCount)
	for id := 1; id <= header.SeatCount; id++ {
		rowText, err := c.queryEval(height, seatRowExpr(realm, host, slug, id))
		if err != nil {
			return headerRecord{}, nil, fmt.Errorf("seat %d: %w", id, err)
		}
		row, err := parseSeatRow(rowText)
		if err != nil {
			return headerRecord{}, nil, fmt.Errorf("seat %d: %w", id, err)
		}
		if row.ID != id {
			return headerRecord{}, nil, fmt.Errorf("seat %d returned ID %d", id, row.ID)
		}
		rows = append(rows, row)
	}
	return header, rows, nil
}

func fetchExchange(c *rpcClient, realm, host, slug string) (headerRecord, []seatRecord, int64, error) {
	height, err := c.latestHeight()
	if err != nil {
		return headerRecord{}, nil, 0, err
	}
	header, rows, err := fetchExchangeAt(c, realm, host, slug, height)
	return header, rows, height, err
}
