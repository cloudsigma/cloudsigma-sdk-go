package cloudsigma

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestServerDefinitionGuideRefusal(t *testing.T) {
	readonly := []string{"jobs", "owner", "resource_uri", "runtime", "status", "uuid"}
	values := []struct {
		name string
		raw  json.RawMessage
	}{{"null", json.RawMessage(`null`)}, {"value", json.RawMessage(`"synthetic-value"`)}}
	for _, key := range readonly {
		for _, v := range values {
			for _, op := range []string{"create", "update"} {
				t.Run(op+"-"+key+"-"+v.name, func(t *testing.T) {
					p := new(guideCreds)
					calls := 0
					c := guideClient(func(*http.Request) (*http.Response, error) { calls++; return nil, nil }, p)
					obj := ServerDefinition{key: append(json.RawMessage(nil), v.raw...)}
					before := guideCopy(obj)
					var err error
					var created []Server
					var updated *Server
					var resp *Response
					if op == "create" {
						created, resp, err = c.Servers.CreateDefinition(context.Background(), []ServerDefinition{obj})
					} else {
						updated, resp, err = c.Servers.UpdateDefinition(context.Background(), "synthetic-id", obj)
					}
					if err == nil || created != nil || updated != nil || resp != nil || !strings.Contains(err.Error(), "readonly server definition field: "+key) ||
						strings.Contains(err.Error(), "synthetic-value") || calls != 0 || p.calls != 0 || !reflect.DeepEqual(obj, before) {
						t.Fatal("refusal boundary violated")
					}
				})
			}
		}
	}
	p := new(guideCreds)
	calls := 0
	c := guideClient(func(*http.Request) (*http.Response, error) { calls++; return nil, nil }, p)
	first := ServerDefinition{"cpu": json.RawMessage(`1`)}
	bad := ServerDefinition{"uuid": json.RawMessage(`null`)}
	a, b := guideCopy(first), guideCopy(bad)
	_, _, err := c.Servers.CreateDefinition(context.Background(), []ServerDefinition{first, bad})
	if err == nil || calls != 0 || p.calls != 0 || !reflect.DeepEqual(first, a) || !reflect.DeepEqual(bad, b) {
		t.Fatal("invalid later batch object dispatched or mutated prefix")
	}
	for _, bad := range []ServerDefinition{nil, {"cpu": json.RawMessage(`{`)}} {
		p := new(guideCreds)
		calls := 0
		c := guideClient(func(*http.Request) (*http.Response, error) { calls++; return nil, nil }, p)
		_, _, err := c.Servers.CreateDefinition(context.Background(), []ServerDefinition{bad})
		if err == nil || calls != 0 || p.calls != 0 {
			t.Fatal("invalid create input dispatched")
		}
	}
}

func TestServerDefinitionGuideConstructionAndIdentityRefusal(t *testing.T) {
	for i, id := range []string{"", "bad/id", "bad?query", "a%2Fb", "a#b", ".."} {
		t.Run("id-"+strconv.Itoa(i), func(t *testing.T) {
			p := new(guideCreds)
			calls := 0
			c := guideClient(func(*http.Request) (*http.Response, error) { calls++; return nil, nil }, p)
			_, _, err := c.Servers.UpdateDefinition(context.Background(), id, ServerDefinition{"cpu": json.RawMessage(`1`)})
			if err == nil || calls != 0 || p.calls != 0 {
				t.Fatal("invalid identifier dispatched")
			}
		})
	}
	p := new(guideCreds)
	calls := 0
	c := guideClient(func(*http.Request) (*http.Response, error) { calls++; return nil, nil }, p)
	_, _, err := c.Servers.CreateDefinition(context.Background(), []ServerDefinition{{"cpu": json.RawMessage(`1`)}, {"cpu": json.RawMessage(`{`)}})
	if err == nil || calls != 0 || p.calls != 0 {
		t.Fatal("invalid later object dispatched prefix")
	}
}
