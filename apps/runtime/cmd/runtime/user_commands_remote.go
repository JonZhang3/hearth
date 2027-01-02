package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/runtimeclient"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// remoteCommand turns the control by paired computers on or off, or changes the
// name of this computer.
func remoteCommand(arguments []string) error {
	if len(arguments) > 1 && arguments[0] == "name" {
		return withRuntime(func(ctx context.Context, client *runtimeclient.Client) error {
			name := strings.Join(arguments[1:], " ")
			state, err := client.UpdateRemoteControl(ctx, c.RemoteControlUpdate{Name: &name})
			if err == nil {
				fmt.Printf("Other computers show this one as %s.\n", state.Name)
			}
			return err
		})
	}
	if len(arguments) != 1 || arguments[0] != "on" && arguments[0] != "off" {
		return usageError()
	}
	return withRuntime(func(ctx context.Context, client *runtimeclient.Client) error {
		return allowRemote(ctx, client, arguments[0] == "on")
	})
}

func allowRemote(ctx context.Context, client *runtimeclient.Client, enabled bool) error {
	if _, err := client.UpdateRemoteControl(ctx, c.RemoteControlUpdate{Enabled: &enabled}); err != nil {
		return err
	}
	if enabled {
		fmt.Println("Paired computers can control this computer.")
	} else {
		fmt.Println("No other computer can control this computer. SSH is not affected.")
	}
	return nil
}

// devicesCommand lists and removes the computers that may control this one.
func devicesCommand(arguments []string) error {
	if len(arguments) != 0 && (len(arguments) < 2 || arguments[0] != "remove") {
		return usageError()
	}
	return withRuntime(func(ctx context.Context, client *runtimeclient.Client) error {
		state, err := client.RemoteControl(ctx)
		if err != nil {
			return err
		}
		if len(arguments) == 0 {
			if !state.Enabled {
				fmt.Println("Remote control is off. Turn it on with: hearth remote on")
			}
			for _, device := range state.Devices {
				seen := "last connected " + localTime(device.LastSeenAt)
				if device.Connected {
					seen = "connected"
				} else if device.LastSeenAt == "" {
					seen = "never connected"
				}
				fmt.Printf("%s\t%s\n", device.Name, seen)
			}
			return nil
		}
		name := strings.Join(arguments[1:], " ")
		var found []c.RemoteControlDevice
		for _, device := range state.Devices {
			if device.Name == name {
				found = append(found, device)
			}
		}
		if len(found) == 0 {
			return fmt.Errorf("no computer named %q. List them with: hearth devices", name)
		}
		// Two of one name cannot be told apart here, and keeping one that should
		// be gone is worse than pairing the other again.
		for _, device := range found {
			if err := client.RemoveDevice(ctx, device.ID); err != nil {
				return err
			}
			fmt.Printf("Removed %s.\n", device.Name)
		}
		return nil
	})
}

func localTime(value string) string {
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return value
	}
	return at.Local().Format("2006-01-02 15:04")
}

// pairCommand shows a code, and asks about the computer that uses it.
func pairCommand(arguments []string) error {
	if len(arguments) != 0 {
		return usageError()
	}
	return withRuntime(func(ctx context.Context, client *runtimeclient.Client) error {
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		state, err := client.RemoteControl(ctx)
		if err != nil {
			return err
		}
		if !state.Enabled {
			if err := allowRemote(ctx, client, true); err != nil {
				return err
			}
		}
		if state, err = client.StartPairing(ctx, false); err != nil {
			return err
		}
		if state.Pairing == nil {
			return errPairingEnded
		}
		// Nobody sees the code once this command has ended.
		defer func() {
			ending, cancel := context.WithTimeout(context.Background(), commandLimit)
			defer cancel()
			_ = client.CancelPairing(ending)
		}()
		fmt.Printf("\n  Pairing code: %s\n\nOn the other computer, open Hearth > Settings > Remote control > Add remote host,\nand enter the code. It works once, until %s.\n", state.Pairing.Code, localTime(state.Pairing.ExpiresAt))
		if state.Pairing.Address != "" {
			fmt.Printf("If it does not find this computer, enter this address there: %s\n", state.Pairing.Address)
		}
		pairing, err := waitForDevice(ctx, client)
		if err != nil {
			return err
		}
		fmt.Printf("\n%q wants to control this computer. It could run commands here.\nThe number on that computer has to be: %s\nAllow it? [y/N] ", pairing.Device, pairing.Number)
		allow, err := askYesNo(ctx)
		if err != nil {
			return err
		}
		if err := client.AnswerPairing(ctx, allow, pairing.Number); err != nil {
			return err
		}
		if allow {
			fmt.Printf("%s can control this computer now.\n", pairing.Device)
		} else {
			fmt.Println("Refused.")
		}
		return nil
	})
}

var errPairingEnded = errors.New("the code has expired or was used up. Try again with: hearth pair")

// waitForDevice returns once a computer has used the code.
func waitForDevice(ctx context.Context, client *runtimeclient.Client) (*c.RemoteControlPairing, error) {
	for {
		state, err := client.RemoteControl(ctx)
		if err != nil {
			return nil, err
		}
		if state.Pairing == nil || state.Pairing.Ended {
			return nil, errPairingEnded
		}
		if state.Pairing.Number != "" {
			return state.Pairing, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// askYesNo reads the answer. Everything but a yes is a no.
func askYesNo(ctx context.Context) (bool, error) {
	line := make(chan string, 1)
	go func() {
		text, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		line <- strings.ToLower(strings.TrimSpace(text))
	}()
	select {
	case text := <-line:
		return text == "y" || text == "yes", nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}
