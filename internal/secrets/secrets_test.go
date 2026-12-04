// Copyright 2026 The flux4swarm Authors
// SPDX-License-Identifier: Apache-2.0

package secrets

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olljanat-ai/flux4swarm/internal/api"
	"github.com/olljanat-ai/flux4swarm/internal/creds"
)

func azureStore(kind, ns string, ref api.SecretKeySelector) *api.SecretStore {
	id, secret := ref, ref
	id.Key, secret.Key = "clientId", "clientSecret"
	return &api.SecretStore{
		TypeMeta: api.TypeMeta{Kind: kind},
		Metadata: api.ObjectMeta{Name: "kv", Namespace: ns},
		Spec: api.SecretStoreSpec{Provider: api.SecretStoreProvider{AzureKV: &api.AzureKVProvider{
			VaultURL: "https://kv.vault.azure.net", TenantID: "t",
			AuthSecretRef: &api.AzureKVAuth{ClientID: &id, ClientSecret: &secret},
		}}},
	}
}

func credsDir(t *testing.T, names ...string) *creds.Store {
	dir := t.TempDir()
	for _, n := range names {
		for _, k := range []string{"clientId", "clientSecret"} {
			if err := os.MkdirAll(filepath.Join(dir, n), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, n, k), []byte(n), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return creds.New(dir)
}

func externalSecret(ns string, ref api.SecretStoreRef) *api.ExternalSecret {
	return &api.ExternalSecret{
		Metadata: api.ObjectMeta{Name: "db", Namespace: ns},
		Spec: api.ExternalSecretSpec{SecretStoreRef: ref,
			Data: []api.ExternalSecretData{{SecretKey: "password", RemoteRef: api.RemoteReference{Key: ns + "--db"}}}},
	}
}

// With namespaced credentials a SecretStore reads <namespace>.<name>, so a
// store in one namespace can't log in as another namespace's identity.
func TestNamespacedCredentials(t *testing.T) {
	c := credsDir(t, "shop.azure-keyvault", "azure-keyvault", "platform.kv")
	ref := api.SecretKeySelector{Name: "azure-keyvault"}

	scoped, err := scopeCredentials(azureStore(api.KindSecretStore, "shop", ref))
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewProvider(scoped, c)
	if err != nil {
		t.Fatal(err)
	}
	if id := p.(*azureKV).clientID; id != "shop.azure-keyvault" {
		t.Errorf("SecretStore in shop used credential %q", id)
	}

	// A store in a namespace without its own credential fails, rather than
	// falling back to the shared one.
	r := &Resolver{Creds: c, NamespacedCredentials: true}
	blog := azureStore(api.KindSecretStore, "blog", ref)
	_, err = r.Resolve(context.Background(), []*api.ExternalSecret{externalSecret("blog", api.SecretStoreRef{Name: "kv"})}, []*api.SecretStore{blog})
	if err == nil || !strings.Contains(err.Error(), "blog.azure-keyvault") {
		t.Fatalf("want missing blog.azure-keyvault, got %v", err)
	}

	// Naming another namespace is refused.
	other := ref
	other.Namespace = "shop"
	if _, err := scopeCredentials(azureStore(api.KindSecretStore, "blog", other)); err == nil {
		t.Fatal("a SecretStore in blog must not read credentials of shop")
	}

	// A ClusterSecretStore reads the plain name, or <namespace>.<name>.
	for sel, want := range map[api.SecretKeySelector]string{
		ref:                                 "azure-keyvault",
		{Name: "kv", Namespace: "platform"}: "platform.kv",
	} {
		scoped, err := scopeCredentials(azureStore(api.KindClusterSecretStore, "", sel))
		if err != nil {
			t.Fatal(err)
		}
		p, err := NewProvider(scoped, c)
		if err != nil {
			t.Fatal(err)
		}
		if id := p.(*azureKV).clientID; id != want {
			t.Errorf("ClusterSecretStore %+v used credential %q, want %q", sel, id, want)
		}
	}

	// Without the option nothing changes.
	p, err = NewProvider(azureStore(api.KindSecretStore, "shop", ref), c)
	if err != nil {
		t.Fatal(err)
	}
	if id := p.(*azureKV).clientID; id != "azure-keyvault" {
		t.Errorf("credential %q without namespaced credentials", id)
	}
}

func TestClusterSecretStoreConditions(t *testing.T) {
	store := &api.SecretStore{
		TypeMeta: api.TypeMeta{Kind: api.KindClusterSecretStore},
		Metadata: api.ObjectMeta{Name: "platform"},
		Spec: api.SecretStoreSpec{
			Provider: api.SecretStoreProvider{Fake: &api.FakeProvider{Data: []api.FakeProviderData{
				{Key: "flux-system--db", Value: "a"}, {Key: "monitoring--db", Value: "b"}, {Key: "shop--db", Value: "c"},
			}}},
			Conditions: []api.ClusterSecretStoreCondition{{Namespaces: []string{"flux-system"}}, {NamespaceRegexes: []string{"^monitoring$"}}},
		},
	}
	r := &Resolver{ClusterStores: map[string]*api.SecretStore{"platform": store}}
	ref := api.SecretStoreRef{Name: "platform", Kind: api.KindClusterSecretStore}
	for _, ns := range []string{"flux-system", "monitoring"} {
		if _, err := r.Resolve(context.Background(), []*api.ExternalSecret{externalSecret(ns, ref)}, nil); err != nil {
			t.Errorf("%s: %v", ns, err)
		}
	}
	_, err := r.Resolve(context.Background(), []*api.ExternalSecret{externalSecret("shop", ref)}, nil)
	if err == nil || !strings.Contains(err.Error(), "not allowed from namespace \"shop\"") {
		t.Errorf("shop: want denied by conditions, got %v", err)
	}

	store.Spec.Conditions = []api.ClusterSecretStoreCondition{{NamespaceSelector: map[string]any{"matchLabels": map[string]any{"a": "b"}}}}
	if _, err := r.Resolve(context.Background(), []*api.ExternalSecret{externalSecret("flux-system", ref)}, nil); err == nil {
		t.Error("namespaceSelector must not be ignored")
	}
}
