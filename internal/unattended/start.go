package unattended

import (
	"context"
	"fmt"
	"strings"
	"time"

	"bootimus/internal/bmc"
	"bootimus/internal/models"
	"bootimus/internal/wol"
)

const (
	StartNow  = "now"
	StartWait = "wait"

	StartedRestart = "restarted"
	StartedPower   = "powered_on"
	StartedWake    = "woken"
	StartedWaiting = "waiting"

	powerTimeout = 30 * time.Second
)

func (o *Orders) Start(ctx context.Context, mac, broadcast string) (string, error) {
	client, err := o.Store.GetClient(mac)
	if err != nil {
		return "", fmt.Errorf("%s is not a known client", mac)
	}
	group := o.group(client)
	if target, ok := bmc.Resolve(client, group); ok {
		return startByManagement(ctx, target)
	}
	if group != nil && group.WOLBroadcastAddr != "" {
		broadcast = group.WOLBroadcastAddr
	}
	if err := wol.SendMagicPacket(client.MACAddress, broadcast); err != nil {
		return "", fmt.Errorf("the wake-up packet could not be sent: %w", err)
	}
	return StartedWake, nil
}

func startByManagement(ctx context.Context, target bmc.Target) (string, error) {
	controller, err := bmc.New(target)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, powerTimeout)
	defer cancel()
	action, started := bmc.PowerRestart, StartedRestart
	if state, err := controller.PowerState(ctx); err == nil && strings.Contains(strings.ToLower(state), "off") {
		action, started = bmc.PowerOn, StartedPower
	}
	if err := controller.SetPower(ctx, action); err != nil {
		return "", fmt.Errorf("remote management could not start the machine: %w", err)
	}
	return started, nil
}

func Disturbs(client *models.Client, group *models.ClientGroup) bool {
	_, ok := bmc.Resolve(client, group)
	return ok
}
