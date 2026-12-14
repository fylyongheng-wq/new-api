package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// main 运行离线人民币余额迁移命令。
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run 预览或导入人工核对的迁移快照，不启用新的计费模式。
func run(args []string) error {
	if len(args) != 2 || (args[0] != "preview" && args[0] != "apply") {
		return fmt.Errorf("usage: cny-wallet-migrate preview|apply plan.json")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var plan model.CNYWalletMigrationPlan
	if args[0] == "apply" {
		input, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		if err := common.Unmarshal(input, &plan); err != nil {
			return err
		}
	}
	db, err := model.OpenCNYWalletMigrationDB()
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	if args[0] == "apply" {
		if err := model.ApplyCNYWalletMigrationPlan(db.WithContext(ctx), plan); err != nil {
			return err
		}
		fmt.Printf("Verified %d accounts, total CNY %s.\n", len(plan.Accounts), plan.Total)
		if plan.Tokens != nil {
			fmt.Printf("Verified %d limited tokens, total CNY %s.\n", len(plan.Tokens), plan.TokenTotal)
		}
		if plan.Subscriptions != nil {
			fmt.Printf("Verified %d active subscription entitlements.\n", len(plan.Subscriptions))
		}
		return nil
	}
	plan, err = model.BuildCNYWalletMigrationPlan(db.WithContext(ctx))
	if err != nil {
		return err
	}
	output, err := common.Marshal(plan)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(args[1], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err := file.Write(output); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
