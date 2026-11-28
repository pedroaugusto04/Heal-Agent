package worker

import (
	"context"
	"fmt"
	"strings"

	"heal-agent/internal/domain"
)

const (
	mainBranch    = "main"
	masterBranch  = "master"
	developBranch = "develop"
)

func (w *Worker) proposeCIPR(ctx context.Context, job domain.IssueJob) (domain.RepairOutcome, error) {
	current, err := w.currentPRSource(ctx, job)
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	if !current {
		return skippedPRRepair(), nil
	}

	w.ensureCILog(ctx, &job)
	result, err := w.repair(ctx, job, job.Revision)
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	if outcome, done := unpublishedRepair(job.Kind, result); done {
		return outcome, nil
	}
	return w.publishCIPR(ctx, job, result)
}

func (w *Worker) currentPRSource(ctx context.Context, job domain.IssueJob) (bool, error) {
	source, err := w.gh.GetPullRequestSource(ctx, job.Repo, job.IssueNumber)
	if err != nil {
		return false, fmt.Errorf("check pull request source: %w", err)
	}
	return source.Open && strings.EqualFold(source.Repo, job.Repo) &&
		source.Branch == job.HeadBranch && strings.EqualFold(source.SHA, job.Revision), nil
}

func skippedPRRepair() domain.RepairOutcome {
	return domain.RepairOutcome{
		Summary: "Automatic repair was skipped because the pull request is closed, its source repository could not be verified as local, or its branch or revision changed. Review it manually.",
	}
}

func (w *Worker) publishCIPR(ctx context.Context, job domain.IssueJob, result domain.RepairResult) (domain.RepairOutcome, error) {
	current, err := w.currentPRSource(ctx, job)
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	if !current {
		return skippedPRRepair(), nil
	}
	defaultBranch, _, err := w.gh.GetDefaultBranch(ctx, job.Repo)
	if err != nil {
		return domain.RepairOutcome{}, fmt.Errorf("check default branch: %w", err)
	}
	sha, protected, err := w.gh.GetBranchStatus(ctx, job.Repo, job.HeadBranch)
	if err != nil {
		return domain.RepairOutcome{}, fmt.Errorf("check repair target branch: %w", err)
	}
	if !strings.EqualFold(sha, job.Revision) {
		return skippedPRRepair(), nil
	}
	if w.prDelivery == deliveryDraftPR || requiresDraftPR(job.HeadBranch, defaultBranch, protected) {
		return w.draftCIPRRepair(ctx, job, result)
	}

	message := fmt.Sprintf("fix(ci): repair test failure in PR #%d\n\n%s Automatic fix for CI failure in workflow run #%d.\n%s",
		job.IssueNumber, domain.RepairCommitMarker, job.WorkflowRunID, result.Explanation)
	commitSHA, err := w.gh.CommitToBranch(ctx, job.Repo, job.HeadBranch, job.Revision, message, result.Changes)
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	return domain.RepairOutcome{
		Summary: formatOutcomeSummary(fmt.Sprintf("Pushed fix commit %.7s to branch %s. ", commitSHA, job.HeadBranch), result),
	}, nil
}

func requiresDraftPR(branch, defaultBranch string, protected bool) bool {
	switch branch {
	case mainBranch, masterBranch, developBranch:
		return true
	default:
		return branch == defaultBranch || protected
	}
}

func (w *Worker) draftCIPRRepair(ctx context.Context, job domain.IssueJob, result domain.RepairResult) (domain.RepairOutcome, error) {
	existing, err := w.gh.FindPullRequest(ctx, job.Repo, job.RepairBranch())
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	if existing != "" {
		return domain.RepairOutcome{Summary: "Draft repair PR already exists.", PRURL: existing}, nil
	}
	prURL, err := w.gh.DraftRepair(ctx, job, job.HeadBranch, job.Revision, result)
	if err != nil {
		return domain.RepairOutcome{}, err
	}
	return domain.RepairOutcome{
		Summary: formatOutcomeSummary("Draft PR opened to resolve CI failure. ", result),
		PRURL:   prURL,
	}, nil
}
