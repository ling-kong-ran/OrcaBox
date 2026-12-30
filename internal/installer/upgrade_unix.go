//go:build linux || darwin

package installer

import (
	"context"
	"errors"

	"orcabox/internal/schema"
)

func RegisteredOrca(string, *schema.Payload) (*schema.RegisteredOrca, error) { return nil, nil }

func waitRegisteredIdle(context.Context, string, string) error {
	return errors.New("本平台的工作台由安装器随包更新")
}

func prepareRegisteredUpgrade(context.Context, *deployment, schema.Progress) error {
	return errors.New("本平台的工作台由安装器随包更新")
}
