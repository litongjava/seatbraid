package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type rpcClient struct {
	url     string
	chainID string
	http    *http.Client
}

// normalizeRPC validates an RPC endpoint and returns one spelling shared by
// the HTTP query client and the gnokey signing adapter. A scheme-less value
// defaults to http, matching the local gnodev examples. Scheme, host, port,
// and path prefix are preserved.
func normalizeRPC(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("RPC endpoint is empty")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid RPC endpoint %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("RPC endpoint %q must use http or https", raw)
	}
	if u.Host == "" {
		return "", fmt.Errorf("RPC endpoint %q has no host", raw)
	}
	if u.User != nil {
		return "", fmt.Errorf("RPC endpoint %q must not contain credentials", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("RPC endpoint %q must not contain a query or fragment", raw)
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u.String(), nil
}

func newRPCClient(raw, chainID string) (*rpcClient, error) {
	endpoint, err := normalizeRPC(raw)
	if err != nil {
		return nil, err
	}
	chainID = strings.TrimSpace(chainID)
	if chainID == "" {
		return nil, fmt.Errorf("chain ID is required")
	}
	return &rpcClient{url: endpoint, chainID: chainID, http: &http.Client{Timeout: 30 * time.Second}}, nil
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
	NodeInfo struct {
		Network string `json:"network"`
	} `json:"node_info"`
	SyncInfo struct {
		LatestBlockHeight string `json:"latest_block_height"`
	} `json:"sync_info"`
}

// status returns the node's chain ID and latest committed height after binding
// both to the configured expectations.
func (c *rpcClient) status() (int64, string, error) {
	var res statusResult
	if err := c.call("status", map[string]any{}, &res); err != nil {
		return 0, "", err
	}
	chainID := strings.TrimSpace(res.NodeInfo.Network)
	if chainID == "" {
		return 0, "", fmt.Errorf("status did not report a chain ID")
	}
	if c.chainID == "" {
		return 0, "", fmt.Errorf("configured chain ID is empty")
	}
	if chainID != c.chainID {
		return 0, "", fmt.Errorf("RPC chain ID %q does not match configured chain ID %q", chainID, c.chainID)
	}
	h, err := strconv.ParseInt(res.SyncInfo.LatestBlockHeight, 10, 64)
	if err != nil {
		return 0, "", fmt.Errorf("latest height %q: %w", res.SyncInfo.LatestBlockHeight, err)
	}
	if h <= 0 {
		return 0, "", fmt.Errorf("latest height %d is not a positive committed height", h)
	}
	return h, chainID, nil
}

func (c *rpcClient) latestHeight() (int64, error) {
	h, _, err := c.status()
	return h, err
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
		Height       json.RawMessage   `json:"height"`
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

func parseResponseHeight(raw json.RawMessage) (int64, bool, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, false, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		text = strings.TrimSpace(text)
		if text == "" {
			return 0, false, nil
		}
		h, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return 0, false, fmt.Errorf("height %q is not an integer", text)
		}
		return h, true, nil
	}
	var number int64
	if err := json.Unmarshal(raw, &number); err != nil {
		return 0, false, fmt.Errorf("height %s is not an integer", raw)
	}
	return number, true, nil
}

func (c *rpcClient) queryEval(height int64, expr string) (string, error) {
	if height <= 0 {
		return "", fmt.Errorf("qeval requires a positive committed height, got %d", height)
	}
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
	if responseHeight, present, err := parseResponseHeight(res.Response.Height); err != nil {
		return "", fmt.Errorf("qeval response: %w", err)
	} else if present && responseHeight != 0 && responseHeight != height {
		return "", fmt.Errorf("qeval returned height %d, requested %d", responseHeight, height)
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
	if header.Host != host || header.Slug != slug {
		return headerRecord{}, nil, fmt.Errorf("header identity %s/%s does not match requested %s/%s",
			header.Host, header.Slug, host, slug)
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

type txQueryResult struct {
	Height    json.RawMessage `json:"height"`
	TxResult  json.RawMessage `json:"tx_result"`
	DeliverTx json.RawMessage `json:"deliver_tx"`
}

type txResponseBase struct {
	Error json.RawMessage `json:"Error"`
	Log   string          `json:"Log"`
	Code  json.RawMessage `json:"Code"`
}

type txDelivery struct {
	Code         json.RawMessage `json:"code"`
	Log          string          `json:"log"`
	Error        json.RawMessage `json:"Error"`
	ResponseBase *txResponseBase `json:"ResponseBase"`
}

func isJSONNull(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s == "" || s == "null"
}

func parseJSONUint32(raw json.RawMessage) (uint32, error) {
	var number uint32
	if err := json.Unmarshal(raw, &number); err == nil {
		return number, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		text = strings.TrimSpace(text)
		value, err := strconv.ParseUint(text, 10, 32)
		if err != nil {
			return 0, fmt.Errorf("%q is not an unsigned 32-bit integer", text)
		}
		return uint32(value), nil
	}
	return 0, fmt.Errorf("%s is not an unsigned 32-bit integer", raw)
}

// decodeTxError extracts human-readable text from an Amino ABCI error value.
// Gno v1.8.0 wraps a StringError as {"@type":...,"value":"..."}; other
// encoders may use a plain string, msg, or a nested value.
func decodeTxError(raw json.RawMessage) (string, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		text = strings.TrimSpace(text)
		if text == "" {
			return "", fmt.Errorf("empty delivery error")
		}
		return text, nil
	}
	var number json.Number
	if err := json.Unmarshal(raw, &number); err == nil {
		return number.String(), nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", fmt.Errorf("unrecognized delivery error %s", raw)
	}
	for _, key := range []string{"msg", "message", "value", "log", "reason"} {
		if nested, ok := fields[key]; ok {
			if text, err := decodeTxError(nested); err == nil && text != "" {
				return text, nil
			}
		}
	}
	return strings.TrimSpace(string(raw)), nil
}

// deliveryOutcomeKeys are the explicit non-code fields that identify a
// delivery outcome. Pinned Gno v1.8.0 Amino JSON always carries
// ResponseBase.Error (null on success); other encoders may report events or a
// log instead.
var deliveryOutcomeKeys = []string{"Error", "Events", "Log", "events", "log"}

// hasDeliveryOutcome reports whether a delivery object names an explicit
// outcome. A null code is not an outcome by itself; counting it would confirm
// an otherwise empty result as code zero.
func hasDeliveryOutcome(fields map[string]json.RawMessage) bool {
	for _, key := range deliveryOutcomeKeys {
		if _, ok := fields[key]; ok {
			return true
		}
	}
	for _, key := range []string{"Code", "code"} {
		if raw, ok := fields[key]; ok && !isJSONNull(raw) {
			return true
		}
	}
	return false
}

// parseTxDelivery decodes one response_deliver_tx value. Amino JSON flattens
// ResponseBase, so a rejection is normally tx_result.Error; nested
// ResponseBase and a numeric code are also accepted. At least one explicit
// delivery outcome field is required, so an empty object or one carrying only
// gas or payload fields is an error rather than a confirmed success. A
// non-nil Error maps to code 1 when the server supplies no numeric code.
func parseTxDelivery(raw json.RawMessage) (uint32, string, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return 0, "", fmt.Errorf("decode: %w", err)
	}
	var delivery txDelivery
	if err := json.Unmarshal(raw, &delivery); err != nil {
		return 0, "", fmt.Errorf("decode: %w", err)
	}
	outcome := hasDeliveryOutcome(fields)
	if !outcome && delivery.ResponseBase != nil {
		var base map[string]json.RawMessage
		if err := json.Unmarshal(fields["ResponseBase"], &base); err == nil {
			outcome = hasDeliveryOutcome(base)
		}
	}
	if !outcome {
		return 0, "", fmt.Errorf("delivery outcome is missing from %s", strings.TrimSpace(string(raw)))
	}
	code := uint32(0)
	codeRaw := delivery.Code
	if isJSONNull(codeRaw) && delivery.ResponseBase != nil {
		codeRaw = delivery.ResponseBase.Code
	}
	if !isJSONNull(codeRaw) {
		value, err := parseJSONUint32(codeRaw)
		if err != nil {
			return 0, "", fmt.Errorf("code: %w", err)
		}
		code = value
	}
	logText := delivery.Log
	if logText == "" && delivery.ResponseBase != nil {
		logText = delivery.ResponseBase.Log
	}
	errorRaw := delivery.Error
	if isJSONNull(errorRaw) && delivery.ResponseBase != nil {
		errorRaw = delivery.ResponseBase.Error
	}
	if !isJSONNull(errorRaw) {
		text, err := decodeTxError(errorRaw)
		if err != nil {
			return 0, "", fmt.Errorf("error field: %w", err)
		}
		if code == 0 {
			code = 1
		}
		if logText == "" {
			logText = text
		} else if !strings.Contains(logText, text) {
			logText = strings.TrimSpace(logText) + ": " + text
		}
	}
	if code != 0 && logText == "" {
		logText = fmt.Sprintf("code %d", code)
	}
	return code, logText, nil
}

// queryTx looks up a broadcast transaction by the base64 hash printed by
// gnokey. It accepts the pinned Gno v1.8.0 Amino encoding, where the int64
// height is a quoted string and delivery failure is a ResponseBase.Error.
// It never treats an unreadable or incomplete response as a successful
// delivery. An error still means the node did not return a usable result; it
// does not by itself prove the transaction was rejected.
func (c *rpcClient) queryTx(hash string) (int64, uint32, string, error) {
	var res txQueryResult
	if err := c.call("tx", map[string]any{"hash": hash}, &res); err != nil {
		return 0, 0, "", err
	}
	height, present, err := parseResponseHeight(res.Height)
	if err != nil {
		return 0, 0, "", fmt.Errorf("tx height: %w", err)
	}
	if !present {
		return 0, 0, "", fmt.Errorf("tx result did not report a committed height")
	}
	if height <= 0 {
		return 0, 0, "", fmt.Errorf("tx height %d is not a positive committed height", height)
	}
	delivery := res.TxResult
	if isJSONNull(delivery) {
		delivery = res.DeliverTx
	}
	if isJSONNull(delivery) {
		return 0, 0, "", fmt.Errorf("tx result did not include a delivery outcome")
	}
	code, logText, err := parseTxDelivery(delivery)
	if err != nil {
		return 0, 0, "", fmt.Errorf("tx delivery: %w", err)
	}
	return height, code, logText, nil
}
