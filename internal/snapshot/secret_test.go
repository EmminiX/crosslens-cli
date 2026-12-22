package snapshot

import "testing"

func TestAdditionalSecretPaths(t *testing.T) {
	for _, name := range []string{".envrc", "infra/prod.tfvars", "test.auto.tfvars", ".vault-token", ".s3cfg", ".boto", ".terraformrc", ".yarnrc.yml", "backup.asc", "secring.gpg", "serviceAccountKey.json", "wp-config.php", "config/database.yml", "config/database.yaml"} {
		if !IsSecretPath(name, nil) {
			t.Errorf("credential path selected: %s", name)
		}
	}
	if IsSecretPath("docs/database.yml", nil) || IsSecretPath("infra/prod.tfvars.example", nil) {
		t.Fatal("credential samples outside sensitive paths were excluded")
	}
}
