package cloudplace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/handoff"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/tickets"
)

// ClaudeAccessRequest identifies the approval and GitHub connection to check.
// The empty account denotes the home's default Claude sign-in.
type ClaudeAccessRequest struct {
	Task, Account, Repository string
}

type ClaudeAccess struct {
	ClaudeAccessRequest
	IsApproved          bool
	HasRepositoryAccess bool
}

type ReadClaudeAccess func(context.Context, ClaudeAccessRequest) (ClaudeAccess, error)

// PreflightClaude returns the packet only after checking the selected
// account, its repository access, task approval, and the handoff screen.
func PreflightClaude(ctx context.Context, packet Packet, account string, report quota.Report, now time.Time, screen func(context.Context, string) (tickets.Screen, error), readAccess ReadClaudeAccess) (string, error) {
	allowance := quota.Allowance("claude", account)
	if report.Weekly(allowance, now).Status != "available" {
		return "", fmt.Errorf("%s has no fresh allowance reading", allowance)
	}
	switch strings.ToLower(strings.TrimSpace(report.Providers[allowance].Plan)) {
	case "pro", "max", "ultra", "team", "enterprise":
	default:
		return "", fmt.Errorf("%s has no verified subscription plan that includes Claude cloud", allowance)
	}
	if readAccess == nil {
		return "", errors.New("Claude cloud has no account and repository approval reader")
	}
	request := ClaudeAccessRequest{Task: packet.Task, Account: account, Repository: packet.Repository}
	access, err := readAccess(ctx, request)
	if err != nil {
		return "", errors.New("Claude cloud approval and GitHub access cannot be verified")
	}
	if access.ClaudeAccessRequest != request {
		return "", errors.New("Claude cloud access was reported for a different task, account or repository")
	}
	if !access.IsApproved {
		return "", errors.New("Claude cloud launch is waiting for approval")
	}
	if !access.HasRepositoryAccess {
		return "", errors.New("the selected Claude account has no verified GitHub access to the repository")
	}
	if screen == nil {
		return "", errors.New("the cloud packet screen is unavailable")
	}
	text := packet.Text()
	policy, err := screen(ctx, text)
	if err != nil {
		return "", errors.New("the cloud packet screen could not be read")
	}
	if refusal := handoff.Refusal(policy, text); refusal != "" {
		return "", errors.New(refusal)
	}
	return text, nil
}
