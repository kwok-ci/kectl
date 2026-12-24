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

package cmd

import (
	"context"
	"fmt"
	"os"

	"github.com/kwok-ci/kectl/pkg/client"
	"github.com/kwok-ci/kectl/pkg/customresource"
	"github.com/kwok-ci/kectl/pkg/printer"
	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

type delFlagpole struct {
	Namespace    string
	Output       string
	Prefix       string
	AllNamespace bool
	All          bool
}

func newCtlDelCommand() *cobra.Command {
	flags := &delFlagpole{}

	cmd := &cobra.Command{
		Args:    cobra.RangeArgs(0, 2),
		Use:     "delete [resource] [name] | [resource]/[name]",
		Aliases: []string{"del"},
		Short:   "Deletes the resource of k8s in etcd",
		RunE: func(cmd *cobra.Command, args []string) error {
			etcdclient, err := clientFromCmd(cmd)
			if err != nil {
				return err
			}
			err = delCommand(cmd.Context(), etcdclient, flags, args)

			if err != nil {
				return fmt.Errorf("%v: %w", args, err)
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&flags.Output, "output", "o", "key", "output format. One of: (json, yaml, key, none).")
	cmd.Flags().StringVarP(&flags.Namespace, "namespace", "n", "", "namespace of resource")
	cmd.Flags().StringVar(&flags.Prefix, "prefix", "/registry", "prefix to prepend to the resource")
	cmd.Flags().BoolVarP(&flags.AllNamespace, "all-namespace", "A", false, "all namespace")
	cmd.Flags().BoolVar(&flags.All, "all", false, "delete everything under the prefix, required if no resource is given")

	return cmd
}

func delCommand(ctx context.Context, etcdclient client.Client, flags *delFlagpole, args []string) error {
	if len(args) == 0 {
		// Without a resource the namespace can not be honored, so do not delete the other ones instead.
		if flags.Namespace != "" {
			return fmt.Errorf("a resource is required to delete from the namespace %q", flags.Namespace)
		}
		if !flags.All {
			return fmt.Errorf("a resource is required, use --all to delete everything under %q", flags.Prefix)
		}
	}

	var targetGr schema.GroupResource
	var targetName string
	var targetNamespace string
	if len(args) != 0 {
		resource, name, hasName, err := parseArgs(args)
		if err != nil {
			return err
		}
		// An empty name would select every object instead of one.
		if hasName && name == "" {
			return fmt.Errorf("resource name must not be empty")
		}
		targetName = name

		customResources := customresource.NewCache(etcdclient, flags.Prefix)
		targetGr, targetNamespace, err = resolveResource(ctx, customResources, resource, flags.Namespace, flags.AllNamespace)
		if err != nil {
			return err
		}
	}

	if flags.All && targetName != "" {
		return fmt.Errorf("a resource name can not be used together with --all")
	}

	opOpts := []client.OpOption{
		client.WithName(targetName, targetNamespace),
		client.WithGR(targetGr),
	}

	p, err := printer.NewPrinter(os.Stdout, flags.Output)
	if err != nil {
		return err
	}

	var count int
	if flags.Output == "key" {
		opOpts = append(opOpts,
			client.WithResponse(func(kv *client.KeyValue) error {
				count++
				return p.Print(kv)
			}),
			client.WithKeysOnly(),
		)
	} else {
		opOpts = append(opOpts,
			client.WithResponse(p.Print),
		)
	}

	err = etcdclient.Delete(ctx, flags.Prefix,
		opOpts...,
	)
	if err != nil {
		return err
	}

	if flags.Output == "key" {
		fmt.Fprintf(os.Stderr, "delete %d keys\n", count)
	}
	return nil
}
