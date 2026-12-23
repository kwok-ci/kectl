/*
Copyright 2024 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package snapshot

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/scheme"
	"github.com/kwok-ci/kectl/pkg/utils/yaml"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestGVRFromGVK(t *testing.T) {
	tests := []struct {
		gvk  schema.GroupVersionKind
		want string
	}{
		{schema.GroupVersionKind{Version: "v1", Kind: "Pod"}, "pods"},
		{schema.GroupVersionKind{Version: "v1", Kind: "Endpoints"}, "endpoints"},
		{schema.GroupVersionKind{Version: "v1", Kind: "Event"}, "events"},
		{schema.GroupVersionKind{Group: "networking.k8s.io", Version: "v1", Kind: "NetworkPolicy"}, "networkpolicies"},
		{schema.GroupVersionKind{Group: "networking.k8s.io", Version: "v1", Kind: "Ingress"}, "ingresses"},
		{schema.GroupVersionKind{Group: "storage.k8s.io", Version: "v1", Kind: "StorageClass"}, "storageclasses"},
		{schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Policy"}, "policies"},
	}
	for _, tt := range tests {
		t.Run(tt.gvk.Kind, func(t *testing.T) {
			got := gvrFromGVK(tt.gvk)
			want := tt.gvk.GroupVersion().WithResource(tt.want)
			if got != want {
				t.Errorf("gvrFromGVK() = %v, want %v", got, want)
			}
		})
	}
}

func TestSaverSkipsUndecodable(t *testing.T) {
	const object = `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"%s","namespace":"x"}}`
	good := func(name string) *mvccpb.KeyValue {
		return &mvccpb.KeyValue{Key: []byte("/registry/configmaps/x/" + name), Value: fmt.Appendf(nil, object, name)}
	}
	unknown, err := (&runtime.Unknown{TypeMeta: runtime.TypeMeta{APIVersion: "v1", Kind: "Future"}}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	kvs := []*mvccpb.KeyValue{
		good("a"),
		{Key: []byte("/registry/secrets/x/encrypted"), Value: []byte("k8s:enc:aescbc:v1:key1:xxxx")},
		{Key: []byte("/registry/futures/x/unknown"), Value: append([]byte("k8s\x00"), unknown...)},
		{Key: []byte("/registry/configmaps/x/nokind"), Value: []byte(`{}`)},
		{Key: []byte("/registry/configmaps/x/compacted")},
		good("b"),
	}

	server := kvsServer{kvs: kvs}

	for _, tt := range []struct {
		name string
		run  func(*Saver, *yaml.Encoder) error
	}{
		{name: "save", run: func(s *Saver, e *yaml.Encoder) error { return s.Save(t.Context(), e) }},
		{name: "record", run: func(s *Saver, e *yaml.Encoder) error { return s.Record(t.Context(), e) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, err := NewSaver(SaveConfig{Client: client.NewClient(&clientv3.Client{KV: server, Watcher: server}), Codecs: scheme.Codecs, Scheme: scheme.Scheme, Prefix: "/registry"})
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			err = tt.run(s, yaml.NewEncoder(&buf))
			if err != nil && !strings.Contains(err.Error(), "watch closed") {
				t.Fatal(err)
			}
			got := buf.String()
			if n := strings.Count(got, "kind: ConfigMap"); n != 2 || !strings.Contains(got, "name: a") || !strings.Contains(got, "name: b") {
				t.Errorf("want only the objects a and b in the recording:\n%s", got)
			}
		})
	}
}

// kvsServer responds with the same key-value pairs to get and watch.
type kvsServer struct {
	clientv3.KV
	clientv3.Watcher
	kvs []*mvccpb.KeyValue
}

func (s kvsServer) Get(context.Context, string, ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	return &clientv3.GetResponse{Header: &etcdserverpb.ResponseHeader{Revision: 1}, Kvs: s.kvs}, nil
}

func (s kvsServer) Watch(context.Context, string, ...clientv3.OpOption) clientv3.WatchChan {
	resp := clientv3.WatchResponse{}
	for _, kv := range s.kvs {
		resp.Events = append(resp.Events, &clientv3.Event{Kv: kv})
	}
	ch := make(chan clientv3.WatchResponse, 1)
	ch <- resp
	close(ch)
	return ch
}
