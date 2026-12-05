package main

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestRewriteClientWSUplinkForcesEnvelopeAndMsgDataSendID(t *testing.T) {
	msg := encodeProtobufString(1, "eve")
	msg = append(msg, encodeProtobufString(2, "bob")...)
	msg = append(msg, encodeProtobufString(4, "client-1")...)

	frame := map[string]any{
		"reqIdentifier": wsSendMsgReqID,
		"sendID":        "eve",
		"operationID":   "op-1",
		"msgIncr":       "incr-1",
		"data":          base64.StdEncoding.EncodeToString(msg),
	}
	raw, _ := json.Marshal(frame)
	out, err := rewriteClientWSUplink(raw, "alice")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got["sendID"] != "alice" {
		t.Fatalf("envelope sendID=%v", got["sendID"])
	}
	data, err := decodeWSDataField(got["data"])
	if err != nil {
		t.Fatal(err)
	}
	sendID, recvID, clientMsgID := readMsgDataStrings(t, data)
	if sendID != "alice" {
		t.Fatalf("MsgData sendID=%q", sendID)
	}
	if recvID != "bob" {
		t.Fatalf("MsgData recvID=%q", recvID)
	}
	if clientMsgID != "client-1" {
		t.Fatalf("MsgData clientMsgID=%q", clientMsgID)
	}
}

func TestRewriteClientWSUplinkLeavesPingAlone(t *testing.T) {
	in := []byte(`{"type":"ping"}`)
	out, err := rewriteClientWSUplink(in, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != string(in) {
		t.Fatalf("ping rewritten: %s", out)
	}
}

func TestForceProtobufStringFieldInsertsWhenMissing(t *testing.T) {
	msg := encodeProtobufString(2, "bob")
	out, err := forceProtobufStringField(msg, 1, "alice")
	if err != nil {
		t.Fatal(err)
	}
	sendID, recvID, _ := readMsgDataStrings(t, out)
	if sendID != "alice" || recvID != "bob" {
		t.Fatalf("sendID=%q recvID=%q", sendID, recvID)
	}
}

func readMsgDataStrings(t *testing.T, msg []byte) (sendID, recvID, clientMsgID string) {
	t.Helper()
	i := 0
	for i < len(msg) {
		key, n := consumeVarint(msg[i:])
		if n <= 0 {
			t.Fatalf("bad key at %d", i)
		}
		i += n
		field := int(key >> 3)
		wire := int(key & 7)
		if wire != 2 {
			t.Fatalf("unexpected wire %d field %d", wire, field)
		}
		_, n2 := consumeVarint(msg[i:])
		length := int(readVarintValue(msg[i : i+n2]))
		i += n2
		val := string(msg[i : i+length])
		i += length
		switch field {
		case 1:
			sendID = val
		case 2:
			recvID = val
		case 4:
			clientMsgID = val
		}
	}
	return
}

func TestRewriteClientWSUplinkStripsToken(t *testing.T) {
	frame := map[string]any{
		"reqIdentifier": 1001,
		"sendID":        "eve",
		"token":         "stolen",
		"operationID":   "op",
		"msgIncr":       "1",
	}
	raw, _ := json.Marshal(frame)
	out, err := rewriteClientWSUplink(raw, "alice")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got["sendID"] != "alice" {
		t.Fatalf("sendID=%v", got["sendID"])
	}
	if _, ok := got["token"]; ok {
		t.Fatal("token must be stripped from uplink")
	}
}
