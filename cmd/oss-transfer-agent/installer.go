package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agent"
	"github.com/MoonWX/oss-transfer/internal/agentinstall"
)

func runEnrollmentInstaller(directory string, options agent.Options, mode string, replace, rollback bool, reconnect string) error {
	options.MasterURL = strings.TrimRight(options.MasterURL, "/")
	installer := agentinstall.Installer{Directory: directory, Options: options}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	switch {
	case rollback && options.JoinToken == "" && options.MasterURL == "":
		return agentinstall.RecoverInterrupted(directory)
	case rollback:
		return installer.Rollback()
	case replace:
		archive, err := installer.Switch(ctx)
		if err == nil {
			fmt.Println(archive)
		}
		return err
	case reconnect != "":
		return installer.Reconnect(ctx, reconnect)
	case mode == "check" || mode == "offline":
		plan, err := installer.Plan(ctx, mode == "check")
		if err == nil {
			fmt.Printf("%s\t%s\n", plan.Action, plan.Origin)
		}
		return err
	default:
		return errors.New("use --plan-enrollment=check or --plan-enrollment=offline")
	}
}
