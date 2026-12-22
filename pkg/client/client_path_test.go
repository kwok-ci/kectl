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

package client

import (
	"context"
	"testing"

	clientv3 "go.etcd.io/etcd/client/v3"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// pathRecorder records the key range of each request sent to etcd.
type pathRecorder struct {
	clientv3.KV
	clientv3.Watcher
	key, end string
}

func (r *pathRecorder) Delete(_ context.Context, key string, opts ...clientv3.OpOption) (*clientv3.DeleteResponse, error) {
	r.key, r.end = key, string(clientv3.OpDelete(key, opts...).RangeBytes())
	return &clientv3.DeleteResponse{}, nil
}

func (r *pathRecorder) Watch(_ context.Context, key string, opts ...clientv3.OpOption) clientv3.WatchChan {
	r.key, r.end = key, string(clientv3.OpGet(key, opts...).RangeBytes())
	ch := make(chan clientv3.WatchResponse)
	close(ch)
	return ch
}

func TestDeleteAndWatchRange(t *testing.T) {
	configMaps := schema.GroupResource{Resource: "configmaps"}
	tests := []struct {
		name    string
		opts    []OpOption
		wantKey string
		wantEnd string
	}{
		{
			name:    "namespace does not match namespaces it is a prefix of",
			opts:    []OpOption{WithGR(configMaps), WithName("", "prod")},
			wantKey: "/registry/configmaps/prod/",
			wantEnd: "/registry/configmaps/prod0",
		},
		{
			name:    "resource does not match resources it is a prefix of",
			opts:    []OpOption{WithGR(configMaps)},
			wantKey: "/registry/configmaps/",
			wantEnd: "/registry/configmaps0",
		},
		{
			name:    "single object",
			opts:    []OpOption{WithGR(configMaps), WithName("a", "prod")},
			wantKey: "/registry/configmaps/prod/a",
		},
		{
			name:    "everything",
			wantKey: "/registry/",
			wantEnd: "/registry0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &pathRecorder{}
			c := &client{client: &clientv3.Client{KV: r, Watcher: r}}

			if err := c.Delete(t.Context(), "/registry", tt.opts...); err != nil {
				t.Fatal(err)
			}
			if r.key != tt.wantKey || r.end != tt.wantEnd {
				t.Errorf("Delete() range = [%q, %q), want [%q, %q)", r.key, r.end, tt.wantKey, tt.wantEnd)
			}

			r.key, r.end = "", ""
			// Only the requested range matters here.
			_ = c.Watch(t.Context(), "/registry", append(tt.opts, WithResponse(func(*KeyValue) error { return nil }))...)
			if r.key != tt.wantKey || r.end != tt.wantEnd {
				t.Errorf("Watch() range = [%q, %q), want [%q, %q)", r.key, r.end, tt.wantKey, tt.wantEnd)
			}
		})
	}
}
