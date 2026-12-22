package api

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"reflect"
	"strings"
)

// Only specialize result objects with preallocated storage. The normal
// decoder handles a top-level null (which clears the pointer), other
// invalid top-level values and all theme edits.
func decodeFirstValue(d *jsontext.Decoder, dst any) error {
	result, ok := dst.(**saveResultRequest)
	if !ok || *result == nil || d.PeekKind() != '{' {
		return jsonv2.UnmarshalDecode(d, dst)
	}
	return (*result).decodeFields(d)
}

// Read numbers directly from the validated JSON tokens. Let encoding/json
// handle strings, nulls and type errors with its existing merge rules.
func (r *saveResultRequest) decodeFields(d *jsontext.Decoder) error {
	if _, err := d.ReadToken(); err != nil {
		return err
	}
	for d.PeekKind() != '}' {
		name, err := d.ReadValue()
		if err != nil {
			return err
		}
		// ReadValue in name position returns a validated quoted string.
		field := r.field(name[1 : len(name)-1])
		if field == nil {
			field = r.foldedField(name)
		}
		if field == nil {
			return &jsonv2.SemanticError{Err: jsonv2.ErrUnknownName}
		}
		if n, ok := field.(*float64); ok && d.PeekKind() == '0' {
			tok, err := d.ReadToken()
			if err != nil {
				return err
			}
			value, err := tok.Float()
			if err != nil {
				return &jsonv2.SemanticError{Err: err}
			}
			*n = value
		} else if err := jsonv2.UnmarshalDecode(d, field); err != nil {
			return err
		}
	}
	_, err := d.ReadToken()
	return err
}

func (r *saveResultRequest) field(name []byte) any {
	switch string(name) {
	case "download_mbps":
		return &r.DownloadMbps
	case "upload_mbps":
		return &r.UploadMbps
	case "latency_ms":
		return &r.LatencyMs
	case "jitter_ms":
		return &r.JitterMs
	case "loaded_latency_ms":
		return &r.LoadedLatencyMs
	case "bufferbloat_grade":
		return &r.BufferbloatGrade
	case "ipv4":
		return &r.IPv4
	case "ipv6":
		return &r.IPv6
	case "server_name":
		return &r.ServerName
	}
	return nil
}

// Preserve the case-insensitive spelling and escaped names accepted by
// encoding/json. Only the uncommon path needs to unquote and fold a key.
var resultFieldNames = func() []string {
	t := reflect.TypeFor[saveResultRequest]()
	names := make([]string, t.NumField())
	for i := range names {
		names[i] = t.Field(i).Tag.Get("json")
	}
	return names
}()

func (r *saveResultRequest) foldedField(raw jsontext.Value) any {
	var buf [32]byte
	name, err := jsontext.AppendUnquote(buf[:0], raw)
	if err != nil {
		return nil
	}
	for _, field := range resultFieldNames {
		if strings.EqualFold(string(name), field) {
			return r.field([]byte(field))
		}
	}
	return nil
}
