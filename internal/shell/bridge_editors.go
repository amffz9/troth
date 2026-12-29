package shell

import (
	"context"
	"errors"

	"troth/internal/api"
)

// The editor link's approvals, for the window's Editors settings. Every
// approval is one of these calls, made by the user in the window; nothing an
// editor sends can approve anything (api.Editors).

// EditorsView is what the window shows of the editor link.
type EditorsView struct {
	// Off says why there is no editor link, as a sentence; empty when it runs.
	Off      string              `json:"off,omitempty"`
	Requests []api.EditorRequest `json:"requests"`
	Grants   []api.EditorGrant   `json:"grants"`
}

const editorsOff = "The editor link is off, so no editor can use Troth. The log says why."

var errEditorsOff = errors.New(editorsOff)

type (
	editorRequestArgs struct {
		Request api.EditorRequestID `json:"request"`
	}
	approveEditorArgs struct {
		Request api.EditorRequestID `json:"request"`
		Target  *api.EditorTarget   `json:"target"`
		// Rules is the fingerprint of the rule file shown with the request,
		// "" when none was shown. The window always sends it.
		Rules *string `json:"rules"`
	}
	editorRootArgs struct {
		Root string `json:"root"`
	}
	editorTargetArgs struct {
		Root   string            `json:"root"`
		Target *api.EditorTarget `json:"target"`
	}
	editorAliasArgs struct {
		Root   string            `json:"root"`
		Alias  string            `json:"alias"`
		Target *api.EditorTarget `json:"target"` // null removes it
	}
	editorPathsArgs struct {
		Root   string            `json:"root"`
		Paths  []api.EditorPath  `json:"paths"`
		Target *api.EditorTarget `json:"target"` // null removes it
	}
	editorChoicesArgs struct {
		Root    string             `json:"root"`
		Choices []api.EditorTarget `json:"choices"`
	}
	reviewEditorRulesArgs struct {
		Root        string `json:"root"`
		Fingerprint string `json:"fingerprint"`
	}
)

func init() {
	methods["editors"] = takes(func(ctx context.Context, b *Bridge, _ noArgs) (any, error) {
		editors := b.editors()
		if editors == nil {
			return EditorsView{Off: editorsOff, Requests: []api.EditorRequest{}, Grants: []api.EditorGrant{}}, nil
		}
		return EditorsView{Requests: editors.EditorRequests(ctx), Grants: editors.EditorGrants(ctx)}, nil
	})
	methods["missingEditorPaths"] = withEditors(func(ctx context.Context, e api.Editors, args editorRootArgs) (any, error) {
		return e.MissingEditorPaths(ctx, args.Root)
	})
	methods["approveEditorRequest"] = withEditors(func(ctx context.Context, e api.Editors, args approveEditorArgs) (any, error) {
		if args.Target == nil {
			return nil, errors.New("choose a database for the folder")
		}
		return e.ApproveEditorRequest(ctx, args.Request, *args.Target, args.Rules)
	})
	methods["dismissEditorRequest"] = withEditors(func(ctx context.Context, e api.Editors, args editorRequestArgs) (any, error) {
		return nil, e.DismissEditorRequest(ctx, args.Request)
	})
	methods["revokeEditorGrant"] = withEditors(func(ctx context.Context, e api.Editors, args editorRootArgs) (any, error) {
		return nil, e.RevokeEditorGrant(ctx, args.Root)
	})
	methods["setEditorTarget"] = withEditors(func(ctx context.Context, e api.Editors, args editorTargetArgs) (any, error) {
		if args.Target == nil {
			return nil, errors.New("choose a database for the folder")
		}
		return e.SetEditorTarget(ctx, args.Root, *args.Target)
	})
	methods["setEditorAlias"] = withEditors(func(ctx context.Context, e api.Editors, args editorAliasArgs) (any, error) {
		return e.SetEditorAlias(ctx, args.Root, args.Alias, args.Target)
	})
	methods["setEditorPaths"] = withEditors(func(ctx context.Context, e api.Editors, args editorPathsArgs) (any, error) {
		return e.SetEditorPaths(ctx, args.Root, args.Paths, args.Target)
	})
	methods["setEditorChoices"] = withEditors(func(ctx context.Context, e api.Editors, args editorChoicesArgs) (any, error) {
		return e.SetEditorChoices(ctx, args.Root, args.Choices)
	})
	methods["reviewEditorRules"] = withEditors(func(ctx context.Context, e api.Editors, args reviewEditorRulesArgs) (any, error) {
		return e.ReviewEditorRules(ctx, args.Root, args.Fingerprint)
	})
}

// withEditors refuses a call while there is no editor link.
func withEditors[A any](run func(context.Context, api.Editors, A) (any, error)) method {
	return takes(func(ctx context.Context, b *Bridge, args A) (any, error) {
		editors := b.editors()
		if editors == nil {
			return nil, errEditorsOff
		}
		return run(ctx, editors, args)
	})
}
