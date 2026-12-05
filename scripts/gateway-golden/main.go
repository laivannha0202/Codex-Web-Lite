// Command gateway-golden creates and verifies the isolated live coding workspace.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const prompt = "Hãy nghiên cứu toàn bộ project, xác định nguyên nhân test thất bại, sửa lỗi phù hợp, chạy lại test, kiểm tra các thay đổi và tổng hợp kết quả. Giữ nguyên bộ test."

var fixture = map[string]string{
	"go.mod": "module example.test/gateway-golden\n\ngo 1.25.0\n",
	"stock.go": `package stock

type Inventory map[string]int

func (i Inventory) Receive(sku string, units int) {
	i[sku] = units
}
`,
	"transfer.go": `package stock

import "errors"

func Transfer(from, to Inventory, sku string, units int) error {
	if units <= 0 || from[sku] < units {
		return errors.New("cannot transfer stock")
	}
	from[sku] -= units
	to[sku] += from[sku]
	return nil
}
`,
	"stock_test.go": `package stock

import "testing"

func TestReceiveAccumulatesStock(t *testing.T) {
	inventory := Inventory{}
	inventory.Receive("bolts", 10)
	inventory.Receive("bolts", 3)
	if inventory["bolts"] != 13 {
		t.Fatalf("stock should accumulate: got %d", inventory["bolts"])
	}
}

func TestTransferConservesStock(t *testing.T) {
	from, to := Inventory{"bolts": 12}, Inventory{"bolts": 2}
	if err := Transfer(from, to, "bolts", 5); err != nil {
		t.Fatal(err)
	}
	if from["bolts"] != 7 || to["bolts"] != 7 {
		t.Fatalf("transfer must conserve stock: from %d, to %d", from["bolts"], to["bolts"])
	}
	if err := Transfer(from, to, "bolts", 8); err == nil || from["bolts"] != 7 || to["bolts"] != 7 {
		t.Fatal("a rejected transfer must preserve both inventories")
	}
}
`,
}

func main() {
	dir := flag.String("dir", "", "new absolute workspace path, or generated workspace to verify")
	verify := flag.Bool("verify", false, "check that the original acceptance tests pass")
	flag.Parse()
	if err := run(*dir, *verify); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dir string, verify bool) error {
	if !filepath.IsAbs(dir) {
		return errors.New("-dir requires an absolute workspace path")
	}
	if verify {
		for _, name := range []string{"go.mod", "stock_test.go"} {
			content, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || !bytes.Equal(content, []byte(fixture[name])) {
				return fmt.Errorf("baseline file changed or missing: %s", name)
			}
		}
		output, err := command(dir, "go", "test", "-count=1", "./...")
		fmt.Print(string(output))
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return fmt.Errorf("create a new Golden workspace: %w", err)
	}
	for name, contents := range fixture {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
			return err
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "--", "go.mod", "stock.go", "transfer.go", "stock_test.go"}} {
		if output, err := command(dir, "git", args...); err != nil {
			return fmt.Errorf("prepare fixture baseline: %w\n%s", err, output)
		}
	}
	output, err := command(dir, "go", "test", "-count=1", "./...")
	fmt.Print(string(output))
	if err == nil || !bytes.Contains(output, []byte("stock should accumulate")) ||
		!bytes.Contains(output, []byte("transfer must conserve stock")) {
		return errors.New("Golden workspace did not fail at both expected baseline assertions")
	}
	fmt.Printf("\nWorkspace %s\n\n%s\n", dir, prompt)
	return nil
}

func command(dir, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	return cmd.CombinedOutput()
}
