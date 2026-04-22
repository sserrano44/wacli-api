package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/wacli/internal/apikeys"
	"github.com/steipete/wacli/internal/out"
)

func newAPIKeysCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "api-keys",
		Aliases: []string{"apikeys"},
		Short:   "Manage API keys for the HTTP server",
	}
	cmd.AddCommand(newAPIKeysCreateCmd(flags))
	cmd.AddCommand(newAPIKeysListCmd(flags))
	cmd.AddCommand(newAPIKeysRevokeCmd(flags))
	cmd.AddCommand(newAPIKeysRotateCmd(flags))
	return cmd
}

func newAPIKeysCreateCmd(flags *rootFlags) *cobra.Command {
	var name string
	var scopesRaw string
	var expires string

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new API key (plaintext shown exactly once)",
		RunE: func(cmd *cobra.Command, args []string) error {
			name = strings.TrimSpace(name)
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			scopes := apikeys.ParseScopeList(scopesRaw)
			if len(scopes) == 0 {
				return fmt.Errorf("--scopes is required (comma-separated)")
			}
			if err := apikeys.ValidateScopes(scopes); err != nil {
				return err
			}
			expiresAt, err := apikeys.ParseExpiry(expires)
			if err != nil {
				return err
			}

			ctx, cancel := withTimeout(context.Background(), flags)
			defer cancel()

			a, lk, err := newApp(ctx, flags, false, true)
			if err != nil {
				return err
			}
			defer closeApp(a, lk)

			rec, plaintext, err := createAPIKey(a.DB(), name, scopes, expiresAt)
			if err != nil {
				return err
			}

			if flags.asJSON {
				return out.WriteJSON(os.Stdout, map[string]any{
					"id":         rec.ID,
					"name":       rec.Name,
					"key_prefix": rec.KeyPrefix,
					"scopes":     rec.Scopes,
					"created_at": rec.CreatedAt.Format(time.RFC3339),
					"expires_at": formatTime(rec.ExpiresAt),
					"key":        plaintext,
				})
			}

			// Human output: one-line key, stderr hints.
			fmt.Fprintln(os.Stdout, plaintext)
			fmt.Fprintln(os.Stderr, "")
			fmt.Fprintf(os.Stderr, "Created API key %s (%s). Save it now — it will not be shown again.\n", rec.ID, rec.Name)
			return nil
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "label for this key (required)")
	cmd.Flags().StringVar(&scopesRaw, "scopes", "", "comma-separated scopes, e.g. read:*,write:messages (required)")
	cmd.Flags().StringVar(&expires, "expires", "never", "duration until expiry (30d, 720h) or 'never'")
	return cmd
}

func newAPIKeysListCmd(flags *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List API keys",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := withTimeout(context.Background(), flags)
			defer cancel()

			a, lk, err := newApp(ctx, flags, false, true)
			if err != nil {
				return err
			}
			defer closeApp(a, lk)

			keys, err := a.DB().ListAPIKeys()
			if err != nil {
				return err
			}

			if flags.asJSON {
				payload := make([]map[string]any, 0, len(keys))
				for _, k := range keys {
					payload = append(payload, map[string]any{
						"id":           k.ID,
						"name":         k.Name,
						"key_prefix":   k.KeyPrefix,
						"scopes":       k.Scopes,
						"created_at":   k.CreatedAt.Format(time.RFC3339),
						"last_used_at": formatTime(k.LastUsedAt),
						"expires_at":   formatTime(k.ExpiresAt),
						"revoked":      k.Revoked(),
					})
				}
				return out.WriteJSON(os.Stdout, payload)
			}

			w := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tNAME\tSCOPES\tCREATED\tLAST USED\tEXPIRES\tREVOKED")
			for _, k := range keys {
				revoked := "-"
				if k.Revoked() {
					revoked = k.RevokedAt.Local().Format("2006-01-02")
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					k.ID,
					truncate(k.Name, 24),
					truncate(strings.Join(k.Scopes, ","), 30),
					k.CreatedAt.Local().Format("2006-01-02"),
					displayTime(k.LastUsedAt, "never"),
					displayTime(k.ExpiresAt, "never"),
					revoked,
				)
			}
			return w.Flush()
		},
	}
}

func newAPIKeysRevokeCmd(flags *rootFlags) *cobra.Command {
	var id string
	cmd := &cobra.Command{
		Use:   "revoke",
		Short: "Revoke an API key by ID",
		RunE: func(cmd *cobra.Command, args []string) error {
			id = strings.TrimSpace(id)
			if id == "" {
				return fmt.Errorf("--id is required")
			}
			ctx, cancel := withTimeout(context.Background(), flags)
			defer cancel()

			a, lk, err := newApp(ctx, flags, false, true)
			if err != nil {
				return err
			}
			defer closeApp(a, lk)

			if err := a.DB().RevokeAPIKey(id); err != nil {
				if errors.Is(err, apikeys.ErrNotFound) {
					return fmt.Errorf("no key with id %q", id)
				}
				if errors.Is(err, apikeys.ErrRevoked) {
					return fmt.Errorf("key %s is already revoked", id)
				}
				return err
			}

			if flags.asJSON {
				return out.WriteJSON(os.Stdout, map[string]any{"id": id, "revoked": true})
			}
			fmt.Fprintf(os.Stdout, "Revoked %s.\n", id)
			return nil
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "key id (required)")
	return cmd
}

func newAPIKeysRotateCmd(flags *rootFlags) *cobra.Command {
	var id string
	var expires string
	cmd := &cobra.Command{
		Use:   "rotate",
		Short: "Revoke the given key and issue a new one with the same name and scopes",
		RunE: func(cmd *cobra.Command, args []string) error {
			id = strings.TrimSpace(id)
			if id == "" {
				return fmt.Errorf("--id is required")
			}
			ctx, cancel := withTimeout(context.Background(), flags)
			defer cancel()

			a, lk, err := newApp(ctx, flags, false, true)
			if err != nil {
				return err
			}
			defer closeApp(a, lk)

			old, err := a.DB().GetAPIKeyByID(id)
			if err != nil {
				if errors.Is(err, apikeys.ErrNotFound) {
					return fmt.Errorf("no key with id %q", id)
				}
				return err
			}

			expiresAt, err := apikeys.ParseExpiry(expires)
			if err != nil {
				return err
			}

			if !old.Revoked() {
				if err := a.DB().RevokeAPIKey(id); err != nil && !errors.Is(err, apikeys.ErrRevoked) {
					return err
				}
			}

			rec, plaintext, err := createAPIKey(a.DB(), old.Name, old.Scopes, expiresAt)
			if err != nil {
				return err
			}

			if flags.asJSON {
				return out.WriteJSON(os.Stdout, map[string]any{
					"old_id":     old.ID,
					"id":         rec.ID,
					"name":       rec.Name,
					"key_prefix": rec.KeyPrefix,
					"scopes":     rec.Scopes,
					"created_at": rec.CreatedAt.Format(time.RFC3339),
					"expires_at": formatTime(rec.ExpiresAt),
					"key":        plaintext,
				})
			}

			fmt.Fprintln(os.Stdout, plaintext)
			fmt.Fprintln(os.Stderr, "")
			fmt.Fprintf(os.Stderr, "Rotated %s -> %s. Save the new key now.\n", old.ID, rec.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "key id (required)")
	cmd.Flags().StringVar(&expires, "expires", "never", "duration until expiry (30d, 720h) or 'never'")
	return cmd
}

// createAPIKey generates a new plaintext key, persists its record, and
// returns both. The plaintext is returned only once; callers are expected
// to print it exactly once to the user and discard it.
func createAPIKey(store apikeys.Store, name string, scopes []string, expiresAt time.Time) (apikeys.Record, string, error) {
	id, err := apikeys.GenerateID()
	if err != nil {
		return apikeys.Record{}, "", err
	}
	plaintext, err := apikeys.GenerateKey()
	if err != nil {
		return apikeys.Record{}, "", err
	}
	rec, err := store.CreateAPIKey(apikeys.CreateParams{
		ID:        id,
		Name:      name,
		KeyHash:   apikeys.HashKey(plaintext),
		KeyPrefix: apikeys.DisplayPrefix(plaintext),
		Scopes:    scopes,
		ExpiresAt: expiresAt,
	})
	if err != nil {
		return apikeys.Record{}, "", err
	}
	return rec, plaintext, nil
}

func formatTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

func displayTime(t time.Time, zero string) string {
	if t.IsZero() {
		return zero
	}
	return t.Local().Format("2006-01-02")
}
