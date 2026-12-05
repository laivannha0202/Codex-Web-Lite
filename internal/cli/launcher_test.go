package cli

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestLauncherRequiresExplicitRoute(t *testing.T) {
	isolate(t)
	var out, stderr bytes.Buffer
	env := Env{Stdout: &out, Stderr: &stderr}
	ctx := context.Background()
	if code := Run(ctx, env, []string{"launch-codex", "exec", "fixture"}); code != 1 || !strings.Contains(stderr.String(), "select a route") {
		t.Fatalf("unconfigured launcher must stop: code=%d stderr=%q", code, stderr.String())
	}
	if code := Run(ctx, env, []string{"codex", "route", "web-direct"}); code != 0 {
		t.Fatal(stderr.String())
	}
	if code := Run(ctx, env, []string{"launch-codex", "exec", "fixture"}); code != 1 || !strings.Contains(stderr.String(), "AUTOMATIC_WEB_BACKEND_BLOCKED") {
		t.Fatalf("Web Direct must stop: code=%d stderr=%q", code, stderr.String())
	}
}

func TestManagedCodexArgs(t *testing.T) {
	for _, args := range [][]string{
		{"--profile", "foreign", "exec"}, {"exec", "-pforeign"},
		{"--config=model_provider=openai"}, {"exec", "-cmodel_provider=openai"},
		{"exec", "--remote", "ws://127.0.0.1:1234"}, {"--oss"}, {"--cd", `D:\thư mục`, "app"},
		{"exec", "--dangerously-bypass-approvals-and-sandbox"}, {"--sandbox", "danger-full-access"},
	} {
		if _, _, err := managedArgs(args, "cwl-plan"); err == nil {
			t.Errorf("managed route accepted %q", args)
		}
	}
	args := []string{"-p", "cwl-plan", "exec", "resume", "--model=example", "--cd", `D:\thư mục`, "--last", "--", "-prompt"}
	want := []string{"exec", "resume", "--cd", `D:\thư mục`, "--last", "--", "-prompt"}
	got, model, err := managedArgs(args, "cwl-plan")
	if err != nil || model != "example" || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q model=%q err=%v", got, model, err)
	}
	for _, args := range [][]string{{"--version"}, {"--help"}, {"exec", "--help"}, {"login", "status"}} {
		if !nativeMetadata(args) {
			t.Errorf("expected an account-free native command: %q", args)
		}
	}
}
