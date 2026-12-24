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

	clientv3 "go.etcd.io/etcd/client/v3"
)

func (c *client) Delete(ctx context.Context, prefix string, opOpts ...OpOption) error {
	opt := opOption(opOpts)
	// This would select every key of etcd.
	if prefix == "" && opt.gr.Empty() {
		return fmt.Errorf("prefix is required")
	}

	path, single, err := getPrefix(prefix, opt.gr, opt.name, opt.namespace)
	if err != nil {
		return err
	}

	opts := []clientv3.OpOption{}

	if !single {
		opts = append(opts, clientv3.WithPrefix())
	}

	if opt.response != nil {
		if opt.keysOnly {
			opts = append(opts, clientv3.WithKeysOnly())
		}
		opts = append(opts, clientv3.WithPrevKV())
	}

	if single {
		var cancel context.CancelFunc
		ctx, cancel = c.withRequestTimeout(ctx)
		defer cancel()
	} else if c.requestTimeout > 0 {
		// Deleting many keys takes long, and etcd completes it even if the request times out.
		// So do not limit it, only make sure that etcd answers.
		if _, err := c.get(ctx, path, clientv3.WithPrefix(), clientv3.WithLimit(1), clientv3.WithKeysOnly()); err != nil {
			return err
		}
	}
	resp, err := c.client.Delete(ctx, path, opts...)
	if err != nil {
		return err
	}

	if opt.response != nil {
		for _, kv := range resp.PrevKvs {
			r := &KeyValue{
				Key:       kv.Key,
				PrevValue: kv.Value,
			}
			err = opt.response(r)
			if err != nil {
				return err
			}
		}
	}
	return nil
}
