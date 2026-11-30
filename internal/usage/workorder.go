package usage

import (
	"fmt"
	"os"

	"github.com/TechX-Corp/xoradlc-plugin/internal/gitx"
	"github.com/TechX-Corp/xoradlc-plugin/internal/link"
)

// workOrderFor returns the WO code the branch checked out at cwd was mapped to (`xdlc link`), or nil.
// Turns are stamped when parsed, so a later relink or branch switch does not move turns already spent.
func workOrderFor(cwd string) *string {
	_, wo := branchWorkOrder(cwd)
	return wo
}

// branchWorkOrder returns the branch checked out at cwd ("" outside a repo or on a detached HEAD)
// and the WO it is linked to (nil when unlinked).
func branchWorkOrder(cwd string) (string, *string) {
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	root := gitx.GitRoot(cwd)
	if root == "" {
		return "", nil
	}
	branch := gitx.GitOut(root, "branch", "--show-current")
	if branch == "" {
		return "", nil
	}
	repoID, _ := gitx.RepoIdentity(root)
	st, ok := link.LinkOf(repoID, branch)
	if !ok {
		return branch, nil
	}
	wo := st["work_order_id"]
	if wo == "" || wo == "<nil>" {
		return branch, nil
	}
	return branch, &wo
}

// unlinkedHint is printed on SessionStart, whose hook stdout both hosts add to the agent's context,
// so the agent gets the branch linked before its turns are reported without a work order.
func unlinkedHint(cwd string) string {
	branch, wo := branchWorkOrder(cwd)
	if branch == "" || wo != nil {
		return ""
	}
	return fmt.Sprintf("Xora DLC: branch %q is not linked to a work order, so AI usage in this session "+
		"is reported without one. Before starting work, ask the Developer which work order and step "+
		"this branch is for, then run `xdlc link <WO> --step <STEP>` (`xdlc link --list` shows their "+
		"in-progress steps). Skip this if the Developer says the work has no work order.", branch)
}

func applyWorkOrder(recs []Record, wo *string) {
	for i := range recs {
		if recs[i].WorkOrderID == nil {
			recs[i].WorkOrderID = wo
		}
	}
}
