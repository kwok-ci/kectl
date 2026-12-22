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
	"testing"

	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"
)

type fakeWatcher struct {
	clientv3.Watcher
	responses []clientv3.WatchResponse
}

func (w *fakeWatcher) Watch(context.Context, string, ...clientv3.OpOption) clientv3.WatchChan {
	ch := make(chan clientv3.WatchResponse, len(w.responses))
	for _, r := range w.responses {
		ch <- r
	}
	close(ch)
	return ch
}

func TestWatchError(t *testing.T) {
	watch := func(ctx context.Context, responses ...clientv3.WatchResponse) error {
		c := &client{client: &clientv3.Client{Watcher: &fakeWatcher{responses: responses}}}
		return c.Watch(ctx, "/registry", WithResponse(func(*KeyValue) error { return nil }))
	}
	compacted := clientv3.WatchResponse{Canceled: true, CompactRevision: 5}

	if err := watch(t.Context(), compacted); !errors.Is(err, rpctypes.ErrCompacted) {
		t.Errorf("compacted: err = %v, want %v", err, rpctypes.ErrCompacted)
	}
	if err := watch(t.Context()); err == nil {
		t.Error("closed: want an error")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := watch(ctx); err != nil {
		t.Errorf("closed by the caller: err = %v, want nil", err)
	}
	if err := watch(ctx, clientv3.WatchResponse{Canceled: true}); err != nil {
		t.Errorf("canceled by the caller: err = %v, want nil", err)
	}
}
