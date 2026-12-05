package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
)

const wsSendMsgReqID = 1003

// rewriteClientWSUplink forces the authenticated user onto OpenIM WS uplink
// frames before they reach msggateway. Non-JSON / ping frames pass through.
// For reqIdentifier=1003, MsgData protobuf field 1 (sendID) is also forced.
func rewriteClientWSUplink(payload []byte, userID string) ([]byte, error) {
	if len(payload) == 0 || userID == "" {
		return payload, nil
	}
	trim := payload
	for len(trim) > 0 && (trim[0] == ' ' || trim[0] == '\n' || trim[0] == '\r' || trim[0] == '\t') {
		trim = trim[1:]
	}
	if len(trim) == 0 || trim[0] != '{' {
		return payload, nil
	}

	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		// Not a JSON envelope (or partial); leave untouched.
		return payload, nil
	}
	if typ, _ := m["type"].(string); typ == "ping" || typ == "pong" || typ == "auth" {
		return payload, nil
	}
	if _, hasSend := m["sendID"]; !hasSend && m["reqIdentifier"] == nil {
		return payload, nil
	}

	m["sendID"] = userID
	// Connection already authenticated; do not forward a client-supplied token.
	delete(m, "token")

	reqID := jsonNumberInt(m["reqIdentifier"])
	if reqID == wsSendMsgReqID {
		raw, err := decodeWSDataField(m["data"])
		if err != nil {
			return nil, fmt.Errorf("ws send data: %w", err)
		}
		if len(raw) > 0 {
			forced, err := forceProtobufStringField(raw, 1, userID)
			if err != nil {
				return nil, fmt.Errorf("ws MsgData sendID: %w", err)
			}
			m["data"] = base64.StdEncoding.EncodeToString(forced)
		}
	}

	out, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func jsonNumberInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	default:
		return 0
	}
}

func decodeWSDataField(v any) ([]byte, error) {
	switch d := v.(type) {
	case nil:
		return nil, nil
	case string:
		if d == "" {
			return nil, nil
		}
		// OpenIM js JSON encoder uses standard base64 for []byte.
		if b, err := base64.StdEncoding.DecodeString(d); err == nil {
			return b, nil
		}
		if b, err := base64.RawStdEncoding.DecodeString(d); err == nil {
			return b, nil
		}
		return base64.URLEncoding.DecodeString(d)
	case []byte:
		return d, nil
	default:
		return nil, fmt.Errorf("unexpected data type %T", v)
	}
}

// forceProtobufStringField replaces (or inserts) a protobuf length-delimited
// string/bytes field, copying all other fields unchanged.
func forceProtobufStringField(msg []byte, fieldNum int, value string) ([]byte, error) {
	out := make([]byte, 0, len(msg)+len(value)+8)
	out = append(out, encodeProtobufString(fieldNum, value)...)
	i := 0
	for i < len(msg) {
		key, n := consumeVarint(msg[i:])
		if n <= 0 {
			return nil, fmt.Errorf("invalid protobuf key at %d", i)
		}
		i += n
		field := int(key >> 3)
		wire := int(key & 7)
		if field == fieldNum && wire == 2 {
			_, n2 := consumeVarint(msg[i:])
			if n2 <= 0 {
				return nil, fmt.Errorf("invalid length for field %d", fieldNum)
			}
			length := int(readVarintValue(msg[i : i+n2]))
			i += n2
			if i+length > len(msg) {
				return nil, fmt.Errorf("truncated string field %d", fieldNum)
			}
			i += length
			continue // drop old value; replacement already written first
		}
		out = append(out, encodeVarint(key)...)
		switch wire {
		case 0: // varint
			_, n2 := consumeVarint(msg[i:])
			if n2 <= 0 {
				return nil, fmt.Errorf("invalid varint field %d", field)
			}
			out = append(out, msg[i:i+n2]...)
			i += n2
		case 1: // 64-bit
			if i+8 > len(msg) {
				return nil, fmt.Errorf("truncated fixed64 field %d", field)
			}
			out = append(out, msg[i:i+8]...)
			i += 8
		case 2: // length-delimited
			_, n2 := consumeVarint(msg[i:])
			if n2 <= 0 {
				return nil, fmt.Errorf("invalid len field %d", field)
			}
			length := int(readVarintValue(msg[i : i+n2]))
			if i+n2+length > len(msg) {
				return nil, fmt.Errorf("truncated bytes field %d", field)
			}
			out = append(out, msg[i:i+n2+length]...)
			i += n2 + length
		case 5: // 32-bit
			if i+4 > len(msg) {
				return nil, fmt.Errorf("truncated fixed32 field %d", field)
			}
			out = append(out, msg[i:i+4]...)
			i += 4
		default:
			return nil, fmt.Errorf("unsupported wire type %d for field %d", wire, field)
		}
	}
	return out, nil
}

func encodeProtobufString(fieldNum int, value string) []byte {
	key := uint64(fieldNum<<3 | 2)
	b := encodeVarint(key)
	vb := []byte(value)
	b = append(b, encodeVarint(uint64(len(vb)))...)
	b = append(b, vb...)
	return b
}

func encodeVarint(v uint64) []byte {
	var buf [10]byte
	n := 0
	for v >= 0x80 {
		buf[n] = byte(v) | 0x80
		v >>= 7
		n++
	}
	buf[n] = byte(v)
	n++
	return buf[:n]
}

func consumeVarint(b []byte) (uint64, int) {
	var x uint64
	for i := 0; i < len(b) && i < 10; i++ {
		c := b[i]
		x |= uint64(c&0x7f) << (7 * i)
		if c < 0x80 {
			return x, i + 1
		}
	}
	return 0, 0
}

func readVarintValue(b []byte) uint64 {
	v, _ := consumeVarint(b)
	return v
}
