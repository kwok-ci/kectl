# kectl (Kubernetes Etcd Control)

Control Kubernetes objects from Etcd, used to prove concepts.

This project was inspired by [jpbetz/auger](https://github.com/jpbetz/auger) and [etcd-io/auger](https://github.com/etcd-io/auger)

## Usage

### Preparation cluster

Create a cluster and expose etcd port, to facilitate the creation of a cluster using kwokctl, this can be any other cluster

``` bash
# brew install kwok
kwokctl create cluster --etcd-port 2379
```

### Get a single resource

Get the kubernetes.default service

``` bash
kectl get services -n default kubernetes
```

### Get the all of the resource

``` bash
kectl get leases -n kube-system
```

### Get the all of the etcd

``` bash
kectl get
``` 

### Custom resources

Custom resources are looked up from the CustomResourceDefinitions stored in etcd,
so the plural, singular, kind and short names all work, with or without the group

``` bash
kectl get crd
kectl get stages.kwok.x-k8s.io
kectl get gateways -n default my-gateway -o yaml
```

Like for built-in resources, the namespace is `default` unless `-n` or `-A` is given.

### Modify immutable data

``` bash
# change the creation time to very long ago
kectl get services -n default kubernetes -o yaml | sed 's/creationTimestamp: .*/creationTimestamp: "2006-01-02T15:04:05Z"/' | kectl put --path -
kubectl get services -n default kubernetes
```

### Patch data

``` bash
# strategic merge patch, the default for built-in resources
kectl patch deployments -n default web -p '{"spec":{"template":{"spec":{"containers":[{"name":"web","image":"nginx"}]}}}}'
# JSON merge patch, the default for custom resources
kectl patch services -n default kubernetes --type merge -p '{"metadata":{"creationTimestamp":"2006-01-02T15:04:05Z"}}'
# JSON patch
kectl patch services -n default kubernetes --type json -p '[{"op":"remove","path":"/metadata/labels/component"}]'
# from a file, in JSON or YAML
kectl patch services -n default kubernetes --patch-file patch.yaml
```

### Manage objects like with kubectl

``` bash
# create or update, compatible with the last applied configuration of kubectl apply
kectl apply -f manifests.yaml
# fails if an object already exists
kectl create -f manifests.yaml
# fails if an object does not exist yet
kectl replace -f manifests.yaml
kectl label pods -n default web tier=frontend old-label-
kectl annotate pods -n default web note=hello --overwrite
```

These write to etcd directly, so there is no admission, no allocation such as of cluster IPs,
and `metadata.generation` does not change.

### Validation of custom resources

All commands that write objects, except for replaying a snapshot, validate custom resources against the schema and the CEL rules of their CustomResourceDefinition,
and refuse unknown fields. Rules that compare with the previous object (`oldSelf`) are not checked,
so that immutable data can still be modified. Use `--validate=false` to store an object anyway.

### Delete data

``` bash
kectl delete services -n default kubernetes
```
