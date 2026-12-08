package gitstats

import (
	"context"
	"errors"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

func upstream(repo *git.Repository, head *plumbing.Reference) (*plumbing.Reference, error) {
	if head == nil || !head.Name().IsBranch() {
		return nil, nil
	}
	cfg, err := repo.Config()
	if err != nil {
		return nil, err
	}
	branch := cfg.Branches[head.Name().Short()]
	if branch == nil || branch.Merge == "" {
		return nil, nil
	}
	var name plumbing.ReferenceName
	if branch.Remote == "." {
		name = branch.Merge
	} else if remote := cfg.Remotes[branch.Remote]; remote != nil {
		for _, fetch := range remote.Fetch {
			if fetch.Validate() == nil && !fetch.IsExactSHA1() && !fetch.IsDelete() && fetch.Match(branch.Merge) {
				name = fetch.Dst(branch.Merge)
				break
			}
		}
	}
	if name == "" {
		return nil, nil
	}
	ref, err := repo.Reference(name, true)
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return nil, nil
	}
	return ref, err
}

func (s *Stats) countCommits(ctx context.Context, repo *git.Repository, head *plumbing.Reference) error {
	ref, err := upstream(repo, head)
	if err != nil || ref == nil {
		return err
	}
	ahead, behind := 0, 0
	if head.Hash() != ref.Hash() {
		shallow, err := repo.Storer.Shallow()
		if err != nil {
			return err
		}
		boundary := make(map[plumbing.Hash]bool, len(shallow))
		for _, hash := range shallow {
			boundary[hash] = true
		}
		const local = 1
		const remote = 2
		seen := make(map[plumbing.Hash]uint8)
		walk := func(start plumbing.Hash, side uint8) error {
			pending := []plumbing.Hash{start}
			for len(pending) > 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
				hash := pending[len(pending)-1]
				pending = pending[:len(pending)-1]
				previous := seen[hash]
				if previous&side != 0 {
					continue
				}
				seen[hash] = previous | side
				switch {
				case side == local:
					ahead++
				case previous == local:
					ahead-- // Shared ancestor, not a local-only commit.
				default:
					behind++
				}
				if boundary[hash] {
					// Beyond a shallow boundary we can't establish reachability.
					return plumbing.ErrObjectNotFound
				}
				commit, err := repo.CommitObject(hash)
				if err != nil {
					return err
				}
				pending = append(pending, commit.ParentHashes...)
			}
			return nil
		}
		err = walk(head.Hash(), local)
		if err == nil {
			err = walk(ref.Hash(), remote)
		}
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			return nil // Incomplete history: keep line stats, omit arrows.
		}
		if err != nil {
			return err
		}
	}
	s.Ahead, s.Behind = &ahead, &behind
	return nil
}
