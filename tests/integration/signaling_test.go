//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"connect.local/api/src/accounts"
	"connect.local/api/src/signaling"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
)

// Uses the built API and actual PostgreSQL sessions, including
// revocation. Only runs inside the empty, dedicated connect_test fixture.
func testProcessSignaling(t *testing.T, client *http.Client, baseURL string, callerBody []byte, username string) {
	t.Helper()
	var caller, callee accounts.Session
	if json.Unmarshal(callerBody, &caller) != nil || caller.Token == "" {
		t.Fatal("missing test caller")
	}
	payload, _ := json.Marshal(map[string]string{"username": username, "password": "a separate signaling integration phrase"})
	res, err := client.Post(baseURL+"/v1/accounts", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal("register signaling peer")
	}
	decodeErr := json.NewDecoder(res.Body).Decode(&callee)
	_ = res.Body.Close()
	if res.StatusCode != 201 || decodeErr != nil || callee.Token == "" {
		t.Fatal("signaling peer registration failed")
	}
	wsClient := &http.Client{Transport: client.Transport}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	read := func(c *websocket.Conn) signaling.Event {
		t.Helper()
		var v signaling.Event
		if wsjson.Read(ctx, c, &v) != nil {
			t.Fatal("read signaling event")
		}
		return v
	}
	connect := func(token string) *websocket.Conn {
		t.Helper()
		c, _, err := websocket.Dial(ctx, strings.Replace(baseURL, "http", "ws", 1)+"/v1/signaling", &websocket.DialOptions{HTTPClient: wsClient, HTTPHeader: http.Header{"Authorization": {"Bearer " + token}, "X-Connect-Call-Alerts": {"1"}}, Subprotocols: []string{signaling.Subprotocol}})
		if err != nil {
			t.Fatal("connect authenticated signaling")
		}
		t.Cleanup(func() { _ = c.CloseNow() })
		if read(c).Type != "ready" {
			t.Fatal("signaling not ready")
		}
		return c
	}
	a, b := connect(caller.Token), connect(callee.Token)
	if wsjson.Write(ctx, a, signaling.Command{Type: "invite", RequestID: uuid.NewString(), ToCIDN: callee.Profile.CIDN}) != nil {
		t.Fatal("send invite")
	}
	out, in := read(a), read(b)
	if out.Call == nil || in.Call == nil || out.Call.ID != in.Call.ID || in.Call.Direction != "incoming" || in.Call.Peer.CIDN != caller.Profile.CIDN {
		t.Fatal("call not routed to authenticated participants")
	}
	if read(a).Type != "ack" {
		t.Fatal("invite not acknowledged")
	}
	if in.Call.AlertToken == "" || out.Call.AlertToken != "" || out.Call.Alerted == nil || *out.Call.Alerted {
		t.Fatal("incorrect initial alert confirmation")
	}
	alert, _ := http.NewRequest(http.MethodPost, baseURL+"/v1/calls/"+in.Call.ID+"/alerted", nil)
	alert.Header.Set("Authorization", "CallReceipt "+in.Call.AlertToken)
	receipt, err := client.Do(alert)
	if err != nil {
		t.Fatal("send alert receipt")
	}
	_ = receipt.Body.Close()
	if receipt.StatusCode != 204 {
		t.Fatal("live PostgreSQL session did not confirm alert")
	}
	for _, conn := range []*websocket.Conn{a, b} {
		event := read(conn)
		if event.Call == nil || event.Call.Alerted == nil || !*event.Call.Alerted || event.Call.State != "ringing" || event.Call.AlertToken != "" {
			t.Fatal("alert receipt did not update both participants")
		}
	}
	if wsjson.Write(ctx, b, signaling.Command{Type: "accept", RequestID: uuid.NewString(), CallID: out.Call.ID}) != nil {
		t.Fatal("send accept")
	}
	acceptedA, acceptedB := read(a), read(b)
	if acceptedA.Call == nil || acceptedB.Call == nil || acceptedA.Call.State != "accepted" || acceptedB.Call.State != "accepted" {
		t.Fatal("accept did not reach both participants")
	}
	if read(b).Type != "ack" {
		t.Fatal("accept not acknowledged")
	}
	request, _ := http.NewRequest(http.MethodDelete, baseURL+"/v1/sessions/current", nil)
	request.Header.Set("Authorization", "Bearer "+callee.Token)
	logout, err := client.Do(request)
	if err != nil {
		t.Fatal("revoke callee session")
	}
	_ = logout.Body.Close()
	if logout.StatusCode != 204 {
		t.Fatal("session was not revoked")
	}
	receipt, err = client.Do(alert)
	if err != nil {
		t.Fatal("recheck revoked alert receipt")
	}
	_ = receipt.Body.Close()
	if receipt.StatusCode != 410 {
		t.Fatal("revoked PostgreSQL session retained alert authority")
	}
	ended := read(a)
	if ended.Call == nil || ended.Call.State != "ended" || ended.Call.Reason != "disconnected" {
		t.Fatal("revocation did not end the peer call")
	}
	if _, _, err := b.Read(ctx); err == nil {
		t.Fatal("revoked signaling connection survived")
	}
}
