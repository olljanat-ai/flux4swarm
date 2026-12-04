// Copyright 2026 The flux4swarm Authors
// SPDX-License-Identifier: Apache-2.0

package importer

import (
	"context"
	"strings"
	"testing"
)

// --secret-key-format names every store key after its namespace, so one
// shared vault can limit each namespace to its own prefix (Azure Key Vault
// ABAC on the secret name).
func TestExportSecretKeyFormat(t *testing.T) {
	fd := stackService()
	fd.services[0].Spec.TaskTemplate.ContainerSpec.Env = append(fd.services[0].Spec.TaskTemplate.ContainerSpec.Env, "DB_PASSWORD=hunter2")
	res, err := Export(context.Background(), fd, Options{Cluster: "prod", SecretStoreProvider: ProviderAzureKV,
		SecretKeyFormat: "{namespace}--{name}", VolSync: true})
	if err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]string{
		"clusters/prod/apps/shop/externalsecret-dbpw.yaml":                "key: shop--dbpw",
		"clusters/prod/apps/shop/externalsecret-web-env.yaml":             "key: shop--web-DB-PASSWORD",
		"clusters/prod/apps/shop/externalsecret-data-volsync-restic.yaml": "key: shop--volsync-restic-password",
	} {
		if got := string(res.Files[f]); !strings.Contains(got, want) {
			t.Errorf("%s: want %q in:\n%s", f, want, got)
		}
	}

	// Without the format the keys keep their old names.
	res, err = Export(context.Background(), stackService(), Options{Cluster: "prod", SecretStoreProvider: ProviderAzureKV, SecretKeyPrefix: "p-"})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(res.Files["clusters/prod/apps/shop/externalsecret-dbpw.yaml"]); !strings.Contains(got, "key: p-shop-dbpw") {
		t.Errorf("default key name changed:\n%s", got)
	}
}

func TestExportSecretKeyFormatRejectsSeparatorInNamespace(t *testing.T) {
	fd := stackService()
	fd.secrets[0].Spec.Name = "shop--admin_dbpw"
	fd.secrets[0].Spec.Labels = map[string]string{"com.docker.stack.namespace": "shop--admin"}
	fd.services = nil
	_, err := Export(context.Background(), fd, Options{Cluster: "prod", SecretKeyFormat: "{namespace}--{name}"})
	if err == nil || !strings.Contains(err.Error(), "shop--admin") {
		t.Fatalf("want an error about namespace shop--admin, got %v", err)
	}
	if _, err := Export(context.Background(), stackService(), Options{Cluster: "prod", SecretKeyFormat: "{namespace}"}); err == nil {
		t.Fatal("a format without {name} must fail")
	}
}

func TestExportKubernetesSecretKeyFormat(t *testing.T) {
	res := exportKube(t, Options{Cluster: "prod", SecretStoreProvider: ProviderAzureKV, SecretKeyFormat: "{namespace}--{name}"}, KubeOptions{})
	if es := file(t, res, "clusters/prod/apps/shop/externalsecret-db.yaml"); !strings.Contains(es, "key: shop--db-password") {
		t.Errorf("key name:\n%s", es)
	}
}
