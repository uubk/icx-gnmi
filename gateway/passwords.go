package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/store"
)

const redacted = "redacted"

var passwordMembers = []string{"password", "enable-password", "jump-password"}

type passwords map[string]string

func passwordKey(member, name string) string {
	return member + "." + name
}

func (doc *targetsDoc) readPasswords(ctx context.Context, s store.Store) error {
	doc.passwords = passwords{}
	if s == nil {
		return nil
	}
	var names []string
	for _, members := range doc.targets {
		for _, m := range members {
			if m.name != flagName {
				continue
			}
			var name string
			if err := json.Unmarshal(m.value, &name); err != nil {
				return fmt.Errorf("target name: %w", err)
			}
			if err := checkName(name); err != nil {
				return err
			}
			names = append(names, name)
		}
	}
	for _, name := range names {
		for _, member := range passwordMembers {
			key := passwordKey(member, name)
			value, err := store.Secret(ctx, s, key)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			doc.passwords[key] = value
		}
	}
	return nil
}

// passwordStore resolves candidates before any part of a Set is persisted.
type passwordStore struct {
	store.Store
	values passwords
}

func (s passwordStore) Load(_ context.Context, key string) ([]byte, error) {
	v, ok := s.values[key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(v), nil
}

func (p passwords) bind(o *options, s store.Store) {
	selected := passwords{}
	for i, dst := range []*string{&o.reach.Target.Password, &o.reach.EnablePassword, &o.reach.Jump.Password} {
		if i == 2 && o.reach.Jump.Addr == "" {
			continue
		}
		key := passwordKey(passwordMembers[i], o.name)
		if value, ok := p[key]; ok {
			*dst = key
			selected[key] = value
		}
	}
	o.reach.Secrets = passwordStore{Store: s, values: selected}
}

func (p passwords) changed(old passwords) (changed, removed map[string][]byte) {
	changed, removed = map[string][]byte{}, map[string][]byte{}
	for k, v := range p {
		if old[k] != v {
			changed[k] = []byte(v)
		}
	}
	for k := range old {
		if _, ok := p[k]; !ok {
			removed[k] = nil
		}
	}
	return changed, removed
}

func isPasswordKeyFlag(name string) bool {
	member, ok := strings.CutSuffix(name, "-secret")
	return ok && isPassword(member)
}

func isPassword(name string) bool { return slices.Contains(passwordMembers, name) }
