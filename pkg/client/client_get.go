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
	"fmt"
	"go.etcd.io/etcd/api/v3/mvccpb"

	clientv3 "go.etcd.io/etcd/client/v3"
)

func (c *client) Get(ctx context.Context, prefix string, opOpts ...OpOption) (rev int64, err error) {
	if prefix == "" {
		return 0, fmt.Errorf("prefix is required")
	}

	opt := opOption(opOpts)
	if opt.response == nil {
		return 0, fmt.Errorf("response is required")
	}

	path, single, err := getPrefix(prefix, opt.gr, opt.name, opt.namespace)
	if err != nil {
		return 0, err
	}

	opts := make([]clientv3.OpOption, 0, 4)

	// specify whether it is a key or a prefix
	if !single {
		// The end is fixed, as the key moves forward when paging.
		opts = append(opts, clientv3.WithRange(clientv3.GetPrefixRangeEnd(path)))
		if opt.pageLimit > 0 {
			opts = append(opts, clientv3.WithLimit(opt.pageLimit))
		}
	}

	if opt.keysOnly {
		opts = append(opts, clientv3.WithKeysOnly())
	}

	// specify an explicit revision and always use it
	if opt.revision != 0 {
		rev = opt.revision
		opts = append(opts, clientv3.WithRev(rev))
	}

	// it is a key or it is not paging
	if single {
		resp, err := c.get(ctx, path, opts...)
		if err != nil {
			return 0, err
		}

		err = iterateGetList(resp.Kvs, opt.response)
		if err != nil {
			return 0, err
		}
		return resp.Header.Revision, nil
	}

	for key := path; ; {
		resp, err := c.get(ctx, key, opts...)
		if err != nil {
			return 0, err
		}

		err = iterateGetList(resp.Kvs, opt.response)
		if err != nil {
			return 0, err
		}

		// if revision is not set, it is set to the revision of the first response.
		if rev == 0 {
			rev = resp.Header.Revision
			opts = append(opts, clientv3.WithRev(resp.Header.Revision))
		}

		if !resp.More {
			break
		}

		// move to next key
		key = string(append(resp.Kvs[len(resp.Kvs)-1].Key, 0))
	}

	return rev, nil
}

func (c *client) get(ctx context.Context, key string, opts ...clientv3.OpOption) (*clientv3.GetResponse, error) {
	ctx, cancel := c.withRequestTimeout(ctx)
	defer cancel()
	return c.client.Get(ctx, key, opts...)
}

func iterateGetList(kvs []*mvccpb.KeyValue, callback func(kv *KeyValue) error) error {
	for _, kv := range kvs {
		err := callback(&KeyValue{
			Key:         kv.Key,
			Value:       kv.Value,
			ModRevision: kv.ModRevision,
		})
		if err != nil {
			return err
		}
	}
	return nil
}
