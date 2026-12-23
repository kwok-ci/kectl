/*
Copyright 2026 The Kubernetes Authors.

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

package cmd

import (
	"context"
	"slices"

	"github.com/kwok-ci/kectl/pkg/client"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
)

// fakeStore is the content of etcd by key.
type fakeStore map[string]string

// newFakeClient creates a client on top of the store.
func newFakeClient(store fakeStore) client.Client {
	return client.NewClient(&clientv3.Client{KV: &fakeKV{store: store, rev: 1, modRevs: map[string]int64{}}})
}

// keys returns the sorted keys.
func (s fakeStore) keys() []string {
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

type fakeKV struct {
	clientv3.KV
	store fakeStore
	// rev is the current revision, modRevs the one each key was last put at.
	rev     int64
	modRevs map[string]int64
}

func (c *fakeKV) match(op clientv3.Op) []*mvccpb.KeyValue {
	key, end := string(op.KeyBytes()), string(op.RangeBytes())
	var kvs []*mvccpb.KeyValue
	for _, k := range c.store.keys() {
		if k == key || (end != "" && k >= key && k < end) {
			kvs = append(kvs, &mvccpb.KeyValue{Key: []byte(k), Value: []byte(c.store[k]), ModRevision: c.modRevs[k]})
		}
	}
	return kvs
}

func (c *fakeKV) Get(_ context.Context, key string, opts ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	return &clientv3.GetResponse{
		Header: &etcdserverpb.ResponseHeader{Revision: c.rev},
		Kvs:    c.match(clientv3.OpGet(key, opts...)),
	}, nil
}

func (c *fakeKV) Put(_ context.Context, key, value string, _ ...clientv3.OpOption) (*clientv3.PutResponse, error) {
	c.rev++
	c.modRevs[key] = c.rev
	c.store[key] = value
	return &clientv3.PutResponse{}, nil
}

func (c *fakeKV) Delete(_ context.Context, key string, opts ...clientv3.OpOption) (*clientv3.DeleteResponse, error) {
	kvs := c.match(clientv3.OpDelete(key, opts...))
	for _, kv := range kvs {
		delete(c.store, string(kv.Key))
	}
	return &clientv3.DeleteResponse{PrevKvs: kvs}, nil
}

func (c *fakeKV) Txn(ctx context.Context) clientv3.Txn {
	return &fakeTxn{ctx: ctx, kv: c}
}

// fakeTxn supports puts that depend on the revision of keys.
type fakeTxn struct {
	clientv3.Txn
	ctx  context.Context
	kv   *fakeKV
	cmps []clientv3.Cmp
	ops  []clientv3.Op
}

func (t *fakeTxn) If(cmps ...clientv3.Cmp) clientv3.Txn {
	t.cmps = cmps
	return t
}

func (t *fakeTxn) Then(ops ...clientv3.Op) clientv3.Txn {
	t.ops = ops
	return t
}

func (t *fakeTxn) Commit() (*clientv3.TxnResponse, error) {
	for _, cmp := range t.cmps {
		if cmp.GetCompare().GetModRevision() != t.kv.modRevs[string(cmp.KeyBytes())] {
			return &clientv3.TxnResponse{}, nil
		}
	}
	resp := &clientv3.TxnResponse{Succeeded: true}
	for _, op := range t.ops {
		if _, err := t.kv.Put(t.ctx, string(op.KeyBytes()), string(op.ValueBytes())); err != nil {
			return nil, err
		}
		resp.Responses = append(resp.Responses, &etcdserverpb.ResponseOp{
			Response: &etcdserverpb.ResponseOp_ResponsePut{ResponsePut: &etcdserverpb.PutResponse{}},
		})
	}
	return resp, nil
}
