// Copyright 2026 The flux4swarm Authors
// SPDX-License-Identifier: Apache-2.0

// Package secrets resolves External Secrets Operator ExternalSecrets into
// Docker secrets by reading the referenced SecretStore providers.
package secrets

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/olljanat-ai/flux4swarm/internal/api"
	"github.com/olljanat-ai/flux4swarm/internal/creds"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Provider reads one value from a store.
type Provider interface {
	Get(ctx context.Context, ref api.RemoteReference) ([]byte, error)
}

// NewProvider builds the provider configured in store.
func NewProvider(store *api.SecretStore, c *creds.Store) (Provider, error) {
	p := store.Spec.Provider
	n := 0
	for _, set := range []bool{p.Vault != nil, p.AzureKV != nil, p.Fake != nil} {
		if set {
			n++
		}
	}
	if n != 1 {
		return nil, fmt.Errorf("%s %s: exactly one supported provider (vault, azurekv, fake) must be set", store.Kind, store.Metadata.Name)
	}
	switch {
	case p.Vault != nil:
		return newVault(p.Vault, c)
	case p.AzureKV != nil:
		return newAzureKV(p.AzureKV, c)
	default:
		return &fake{data: p.Fake.Data}, nil
	}
}

// Resolver turns ExternalSecrets into the Kubernetes Secrets ESO would create.
type Resolver struct {
	Creds *creds.Store
	// ClusterStores are ClusterSecretStores known to the controller; they
	// are visible to every Kustomization.
	ClusterStores map[string]*api.SecretStore
	// NamespacedCredentials scopes credentials to namespaces, as Kubernetes
	// does with Secrets: the authSecretRef {name: N} of a SecretStore in
	// namespace X reads the credential X.N (Docker secret "X.N"), and a
	// reference to another namespace fails. A ClusterSecretStore reads N,
	// or X.N for a reference with namespace X. Namespace names can't contain
	// a dot, so no namespace can reach the credentials of another.
	NamespacedCredentials bool
}

// defaultNamespace is the namespace of objects that name none.
const defaultNamespace = "default"

// scopeCredentials returns store with its credential references renamed to
// the namespaced credential names (see NamespacedCredentials).
func scopeCredentials(store *api.SecretStore) (*api.SecretStore, error) {
	b, err := json.Marshal(store)
	if err != nil {
		return nil, err
	}
	cp := &api.SecretStore{}
	if err := json.Unmarshal(b, cp); err != nil {
		return nil, err
	}
	ns := store.Metadata.Namespace
	if ns == "" {
		ns = defaultNamespace
	}
	for _, sel := range credentialRefs(&cp.Spec.Provider) {
		if store.Kind == api.KindClusterSecretStore {
			if sel.Namespace != "" {
				sel.Name = sel.Namespace + "." + sel.Name
			}
			continue
		}
		if sel.Namespace != "" && sel.Namespace != ns {
			return nil, fmt.Errorf("SecretStore %s/%s: credentials %s/%s belong to another namespace", ns, store.Metadata.Name, sel.Namespace, sel.Name)
		}
		sel.Name = ns + "." + sel.Name
	}
	return cp, nil
}

// credentialRefs returns every credential reference of a provider.
func credentialRefs(p *api.SecretStoreProvider) []*api.SecretKeySelector {
	var out []*api.SecretKeySelector
	if v := p.Vault; v != nil {
		out = append(out, v.Auth.TokenSecretRef)
		if a := v.Auth.AppRole; a != nil {
			out = append(out, a.RoleRef, &a.SecretRef)
		}
	}
	if z := p.AzureKV; z != nil && z.AuthSecretRef != nil {
		out = append(out, z.AuthSecretRef.ClientID, z.AuthSecretRef.ClientSecret)
	}
	return slices.DeleteFunc(out, func(s *api.SecretKeySelector) bool { return s == nil })
}

// allowedIn reports whether ExternalSecrets in namespace ns may use the
// ClusterSecretStore store, following spec.conditions like ESO.
func allowedIn(store *api.SecretStore, ns string) error {
	if len(store.Spec.Conditions) == 0 {
		return nil
	}
	for _, c := range store.Spec.Conditions {
		if c.NamespaceSelector != nil {
			return fmt.Errorf("ClusterSecretStore %s: conditions.namespaceSelector is not supported, use namespaces or namespaceRegexes", store.Metadata.Name)
		}
		if slices.Contains(c.Namespaces, ns) {
			return nil
		}
		for _, re := range c.NamespaceRegexes {
			ok, err := regexp.MatchString(re, ns)
			if err != nil {
				return fmt.Errorf("ClusterSecretStore %s: conditions.namespaceRegexes: %w", store.Metadata.Name, err)
			}
			if ok {
				return nil
			}
		}
	}
	return fmt.Errorf("using ClusterSecretStore %q is not allowed from namespace %q: denied by spec.conditions", store.Metadata.Name, ns)
}

// Resolve fetches the values for every ExternalSecret and returns one
// Secret per ExternalSecret, named after spec.target.name. stores are the
// SecretStores (and ClusterSecretStores) from the same build.
func (r *Resolver) Resolve(ctx context.Context, externals []*api.ExternalSecret, stores []*api.SecretStore) ([]*corev1.Secret, error) {
	local := map[string]*api.SecretStore{}
	cluster := map[string]*api.SecretStore{}
	for k, v := range r.ClusterStores {
		cluster[k] = v
	}
	for _, s := range stores {
		if s.Kind == api.KindClusterSecretStore {
			cluster[s.Metadata.Name] = s
		} else {
			local[s.Metadata.Namespace+"/"+s.Metadata.Name] = s
		}
	}
	providers := map[*api.SecretStore]Provider{}
	var out []*corev1.Secret
	for _, es := range externals {
		if len(es.Spec.DataFrom) > 0 {
			return nil, fmt.Errorf("ExternalSecret %s: dataFrom is not supported, use data", es.Metadata.NamespacedName())
		}
		if len(es.Spec.Data) == 0 {
			return nil, fmt.Errorf("ExternalSecret %s: spec.data is empty", es.Metadata.NamespacedName())
		}
		var store *api.SecretStore
		ref := es.Spec.SecretStoreRef
		if ref.Kind == api.KindClusterSecretStore {
			store = cluster[ref.Name]
		} else {
			store = local[es.Metadata.Namespace+"/"+ref.Name]
		}
		if store == nil {
			kind := ref.Kind
			if kind == "" {
				kind = api.KindSecretStore
			}
			return nil, fmt.Errorf("ExternalSecret %s: %s %q not found", es.Metadata.NamespacedName(), kind, ref.Name)
		}
		if ref.Kind == api.KindClusterSecretStore {
			ns := es.Metadata.Namespace
			if ns == "" {
				ns = defaultNamespace
			}
			if err := allowedIn(store, ns); err != nil {
				return nil, fmt.Errorf("ExternalSecret %s: %w", es.Metadata.NamespacedName(), err)
			}
		}
		p, ok := providers[store]
		if !ok {
			cfg := store
			if r.NamespacedCredentials {
				var err error
				if cfg, err = scopeCredentials(store); err != nil {
					return nil, err
				}
			}
			var err error
			if p, err = NewProvider(cfg, r.Creds); err != nil {
				return nil, err
			}
			providers[store] = p
		}
		target := es.Spec.Target.Name
		if target == "" {
			target = es.Metadata.Name
		}
		var labels map[string]string
		if es.Spec.Target.Template != nil {
			labels = es.Spec.Target.Template.Metadata.Labels
		}
		sec := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: target, Namespace: es.Metadata.Namespace, Labels: labels},
			Data:       map[string][]byte{},
		}
		for _, d := range es.Spec.Data {
			v, err := p.Get(ctx, d.RemoteRef)
			if err != nil {
				return nil, fmt.Errorf("ExternalSecret %s: key %q: %w", es.Metadata.NamespacedName(), d.RemoteRef.Key, err)
			}
			if strings.EqualFold(d.RemoteRef.DecodingStrategy, "Base64") {
				dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(v)))
				if err != nil {
					return nil, fmt.Errorf("ExternalSecret %s: key %q: decodingStrategy Base64: %w", es.Metadata.NamespacedName(), d.RemoteRef.Key, err)
				}
				v = dec
			}
			sec.Data[d.SecretKey] = v
		}
		out = append(out, sec)
	}
	return out, nil
}

// property extracts a property from a JSON document, following ESO: a
// dotted path into nested objects. Strings are returned without quotes.
func property(doc []byte, prop string) ([]byte, error) {
	if prop == "" {
		return doc, nil
	}
	var v any
	if err := json.Unmarshal(doc, &v); err != nil {
		return nil, fmt.Errorf("value is not JSON, cannot read property %q", prop)
	}
	return pick(v, prop)
}

func pick(v any, prop string) ([]byte, error) {
	cur := v
	for _, part := range strings.Split(prop, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("property %q not found", prop)
		}
		if cur, ok = m[part]; !ok {
			// ESO also accepts keys that contain dots.
			if val, ok2 := m[prop]; ok2 {
				cur = val
				break
			}
			return nil, fmt.Errorf("property %q not found", prop)
		}
	}
	if s, ok := cur.(string); ok {
		return []byte(s), nil
	}
	return json.Marshal(cur)
}

type fake struct{ data []api.FakeProviderData }

func (f *fake) Get(_ context.Context, ref api.RemoteReference) ([]byte, error) {
	for _, d := range f.data {
		if d.Key == ref.Key && (ref.Version == "" || d.Version == ref.Version) {
			return property([]byte(d.Value), ref.Property)
		}
	}
	return nil, fmt.Errorf("not found in fake store")
}
