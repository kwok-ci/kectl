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
	"time"

	"github.com/kwok-ci/kectl/pkg/encoding"
	"github.com/kwok-ci/kectl/pkg/scheme"
	clientv3 "go.etcd.io/etcd/client/v3"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Client is an interface that defines the operations that can be performed on an etcd client.
type Client interface {
	// Get is a method that retrieves a key-value pair from the etcd server.
	// It returns the revision of the key-value pair
	Get(ctx context.Context, prefix string, opOpts ...OpOption) (rev int64, err error)

	// Watch is a method that watches for changes to a key-value pair on the etcd server.
	Watch(ctx context.Context, prefix string, opOpts ...OpOption) error

	// Delete is a method that deletes a key-value pair from the etcd server.
	Delete(ctx context.Context, prefix string, opOpts ...OpOption) error

	// Put is a method that sets a key-value pair on the etcd server.
	Put(ctx context.Context, prefix string, value []byte, opOpts ...OpOption) error
}

// client is the etcd client.
type client struct {
	client         *clientv3.Client
	requestTimeout time.Duration
}

// withRequestTimeout bounds a single etcd request, no timeout is applied if it is not set.
func (c *client) withRequestTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.requestTimeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, c.requestTimeout)
}

// ClientOption is the option for the client.
type ClientOption func(*client)

// WithRequestTimeout sets the timeout of each get, put and delete request.
// A paginated get applies it to every page. Watches and the deletion of several objects are not limited.
func WithRequestTimeout(timeout time.Duration) ClientOption {
	return func(c *client) {
		c.requestTimeout = timeout
	}
}

// NewClient creates a new client on top of the etcd client.
func NewClient(cli *clientv3.Client, opts ...ClientOption) Client {
	c := &client{
		client: cli,
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// ErrConflict means that the target has been modified in the meantime.
var ErrConflict = errors.New("the object has been modified")

// Op is the option for the operation.
type Op struct {
	gr        schema.GroupResource
	name      string
	namespace string
	response  func(kv *KeyValue) error
	pageLimit int64
	keysOnly  bool
	revision  int64
	modRev    *int64
}

// OpOption is the option for the operation.
type OpOption func(*Op)

// WithGR sets the gr for the target.
func WithGR(gr schema.GroupResource) OpOption {
	return func(o *Op) {
		o.gr = gr
	}
}

// WithName sets the name and namespace for the target.
func WithName(name, namespace string) OpOption {
	return func(o *Op) {
		o.name = name
		o.namespace = namespace
	}
}

// WithResponse sets the response callback for the target.
func WithResponse(response func(kv *KeyValue) error) OpOption {
	return func(o *Op) {
		o.response = response
	}
}

// WithPageLimit sets the page limit for the target.
func WithPageLimit(pageLimit int64) OpOption {
	return func(o *Op) {
		o.pageLimit = pageLimit
	}
}

// WithKeysOnly sets the keys only for the target.
func WithKeysOnly() OpOption {
	return func(o *Op) {
		o.keysOnly = true
	}
}

// WithRevision sets the revision for the target.
func WithRevision(revision int64) OpOption {
	return func(o *Op) {
		o.revision = revision
	}
}

// WithModRevision only puts the target if it was last modified at the revision,
// otherwise the put fails with ErrConflict.
func WithModRevision(revision int64) OpOption {
	return func(o *Op) {
		o.modRev = &revision
	}
}

func opOption(opts []OpOption) Op {
	var opt Op
	for _, o := range opts {
		o(&opt)
	}
	return opt
}

// KeyValue is the key-value pair.
type KeyValue struct {
	Key       []byte
	Value     []byte
	PrevValue []byte
	// ModRevision is the revision of the last modification, it is only set by Get.
	ModRevision int64
}

// PrefixFromGR returns the prefix of the given GroupResource.
func PrefixFromGR(gr schema.GroupResource) (prefix string, err error) {
	groupPrefix := false

	if _, ok := specialDefaultMediaTypes[gr.Group]; ok {
		groupPrefix = true
	} else {
		groupPrefix = scheme.IsCustomGroup(gr.Group)
	}

	if prefix, ok := specialDefaultResourcePrefixes[gr]; ok {
		return prefix, nil
	}

	if groupPrefix {
		return gr.Group + "/" + gr.Resource, nil
	}

	return gr.Resource, nil
}

// MediaTypeFromGR returns the media type of the given GroupResource.
func MediaTypeFromGR(gr schema.GroupResource) (mediaType string, err error) {
	mediaType = encoding.JSONMediaType

	if _, ok := specialDefaultMediaTypes[gr.Group]; ok {
		return mediaType, nil
	}

	if !scheme.IsCustomGroup(gr.Group) {
		return encoding.StorageBinaryMediaType, nil
	}

	return mediaType, nil
}
