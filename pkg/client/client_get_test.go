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
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// pagedKV serves sorted keys the way etcd does, honoring the range and the limit.
type pagedKV struct {
	clientv3.KV
	keys     []string
	requests []clientv3.Op
}

func (f *pagedKV) Get(_ context.Context, key string, opts ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	op := clientv3.OpGet(key, opts...)
	f.requests = append(f.requests, op)

	resp := &clientv3.GetResponse{Header: &etcdserverpb.ResponseHeader{Revision: 7}}
	for _, k := range f.keys {
		if k < key || k >= string(op.RangeBytes()) {
			continue
		}
		if op.Limit() > 0 && int64(len(resp.Kvs)) == op.Limit() {
			resp.More = true
			break
		}
		resp.Kvs = append(resp.Kvs, &mvccpb.KeyValue{Key: []byte(k)})
	}
	return resp, nil
}

func TestGetPaging(t *testing.T) {
	var want []string
	for i := range 5 {
		want = append(want, fmt.Sprintf("/registry/pods/x/%d", i))
	}
	tests := []struct {
		limit        int64
		wantRequests int
	}{
		{limit: 0, wantRequests: 1},
		{limit: 1, wantRequests: 5},
		{limit: 2, wantRequests: 3},
		{limit: 5, wantRequests: 1},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("limit %d", tt.limit), func(t *testing.T) {
			// The last key is outside of the prefix and must never be returned.
			kv := &pagedKV{keys: append(slices.Clone(want), "/registry0")}
			c := &client{client: &clientv3.Client{KV: kv}}

			var got []string
			rev, err := c.Get(t.Context(), "/registry",
				WithPageLimit(tt.limit),
				WithKeysOnly(),
				WithResponse(func(kv *KeyValue) error {
					got = append(got, string(kv.Key))
					return nil
				}),
			)
			if err != nil {
				t.Fatal(err)
			}
			if rev != 7 {
				t.Errorf("Get() revision = %d, want 7", rev)
			}
			if !slices.Equal(got, want) {
				t.Errorf("Get() keys = %v, want %v", got, want)
			}
			if len(kv.requests) != tt.wantRequests {
				t.Errorf("Get() sent %d requests, want %d", len(kv.requests), tt.wantRequests)
			}
			for i, op := range kv.requests {
				if !op.IsKeysOnly() {
					t.Errorf("request %d is not keys only", i)
				}
				if i > 0 && op.Rev() != 7 {
					t.Errorf("request %d reads revision %d, want 7", i, op.Rev())
				}
			}
		})
	}
}

// stuckKV never answers.
type stuckKV struct {
	clientv3.KV
}

func (stuckKV) Get(ctx context.Context, _ string, _ ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (stuckKV) Put(ctx context.Context, _, _ string, _ ...clientv3.OpOption) (*clientv3.PutResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (stuckKV) Delete(ctx context.Context, _ string, _ ...clientv3.OpOption) (*clientv3.DeleteResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestRequestTimeout(t *testing.T) {
	c := &client{client: &clientv3.Client{KV: stuckKV{}}}
	WithRequestTimeout(10 * time.Millisecond)(c)

	response := WithResponse(func(*KeyValue) error { return nil })
	single := []OpOption{WithGR(schema.GroupResource{Resource: "pods"}), WithName("a", "x"), response}
	for name, call := range map[string]func(context.Context) error{
		"get list": func(ctx context.Context) error {
			_, err := c.Get(ctx, "/registry", response)
			return err
		},
		"get single": func(ctx context.Context) error {
			_, err := c.Get(ctx, "/registry", single...)
			return err
		},
		"put":         func(ctx context.Context) error { return c.Put(ctx, "/registry", nil, single...) },
		"delete list": func(ctx context.Context) error { return c.Delete(ctx, "/registry", response) },
		"delete":      func(ctx context.Context) error { return c.Delete(ctx, "/registry", single...) },
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if err := call(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("err = %v, want %v", err, context.DeadlineExceeded)
			}
			if ctx.Err() != nil {
				t.Error("the request was not bounded by the request timeout")
			}
		})
	}
}

// slowDeleteKV answers a get at once, but a delete only after a while.
type slowDeleteKV struct {
	pagedKV
}

func (*slowDeleteKV) Delete(ctx context.Context, _ string, _ ...clientv3.OpOption) (*clientv3.DeleteResponse, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(100 * time.Millisecond):
		return &clientv3.DeleteResponse{}, nil
	}
}

func TestDeleteListIsNotLimited(t *testing.T) {
	c := NewClient(&clientv3.Client{KV: &slowDeleteKV{}}, WithRequestTimeout(10*time.Millisecond))
	if err := c.Delete(t.Context(), "/registry"); err != nil {
		t.Errorf("err = %v, want the deletion to complete", err)
	}
}
