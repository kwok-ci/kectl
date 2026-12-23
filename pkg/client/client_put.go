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

func (c *client) Put(ctx context.Context, prefix string, value []byte, opOpts ...OpOption) error {
	opt := opOption(opOpts)
	path, single, err := getPrefix(prefix, opt.gr, opt.name, opt.namespace)
	if err != nil {
		return err
	}
	if !single {
		return fmt.Errorf("put only support single")
	}

	opts := []clientv3.OpOption{}

	if opt.response != nil {
		if opt.keysOnly {
			opts = append(opts, clientv3.WithKeysOnly())
		}
		opts = append(opts, clientv3.WithPrevKV())
	}

	prevKv, err := c.put(ctx, path, string(value), opt.modRev, opts)
	if err != nil {
		return err
	}

	if opt.response != nil {
		var r *KeyValue
		if prevKv != nil {
			r = &KeyValue{
				Key:       prevKv.Key,
				Value:     value,
				PrevValue: prevKv.Value,
			}
		} else {
			r = &KeyValue{
				Key:   []byte(path),
				Value: value,
			}
		}
		err = opt.response(r)
		if err != nil {
			return err
		}
	}
	return nil
}

// put returns the previous value, if it is asked for by the options.
func (c *client) put(ctx context.Context, path, value string, modRev *int64, opts []clientv3.OpOption) (*mvccpb.KeyValue, error) {
	ctx, cancel := c.withRequestTimeout(ctx)
	defer cancel()

	if modRev == nil {
		resp, err := c.client.Put(ctx, path, value, opts...)
		if err != nil {
			return nil, err
		}
		return resp.PrevKv, nil
	}

	resp, err := c.client.Txn(ctx).
		If(clientv3.Compare(clientv3.ModRevision(path), "=", *modRev)).
		Then(clientv3.OpPut(path, value, opts...)).
		Commit()
	if err != nil {
		return nil, err
	}
	if !resp.Succeeded {
		return nil, ErrConflict
	}
	return resp.Responses[0].GetResponsePut().PrevKv, nil
}
