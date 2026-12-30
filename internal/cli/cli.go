package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/black-sight/lure/internal/api"
	"github.com/black-sight/lure/internal/auth"
	"github.com/black-sight/lure/internal/campaigns"
	"github.com/black-sight/lure/internal/config"
	"github.com/black-sight/lure/internal/fault"
	"github.com/black-sight/lure/internal/library"
	"github.com/black-sight/lure/internal/participant"
	"github.com/black-sight/lure/internal/qr"
	"github.com/spf13/cobra"
	"go.etcd.io/bbolt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

func New(version string) *cobra.Command {
	var directory, listen, participantListen, publicURL, destination, format, output string
	root := &cobra.Command{Use: "lure", Short: "Self-hosted phishing simulations and QR tools", Long: "Blacksight Lure — local email and QR campaigns for security awareness.", SilenceErrors: true, SilenceUsage: true, Version: version}
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().StringVar(&directory, "data-dir", config.DefaultDirectory(), "Private directory for the local credential and QR library")
	init := &cobra.Command{Use: "init", Short: "Create the local dashboard credential", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if err := config.PrepareDirectory(directory); err != nil {
			return err
		}
		if err := auth.Create(filepath.Join(directory, "admin.token")); err != nil {
			return err
		}
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "Local dashboard initialized. Use the private admin.token file to sign in.")
		return err
	}}
	serverCmd := &cobra.Command{Use: "serve", Short: "Open the dashboard and campaign listener", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return serve(cmd, directory, listen, participantListen, publicURL, version)
	}}
	serverCmd.Flags().StringVar(&listen, "listen", config.DefaultListen, "Loopback IP and port")
	serverCmd.Flags().StringVar(&participantListen, "participant-listen", "127.0.0.1:3492", "Campaign listener IP and port; contains no administrator routes")
	serverCmd.Flags().StringVar(&publicURL, "public-url", "", "HTTPS origin for campaign links; defaults to the local participant listener")
	generate := &cobra.Command{Use: "qr", Short: "Write a QR image for a web address", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		data, err := qr.Render(destination, format)
		if err != nil {
			return err
		}
		if err = writeImage(output, data); err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), "QR image created.")
		return err
	}}
	generate.Flags().StringVar(&destination, "url", "", "HTTP or HTTPS destination, encoded exactly as supplied")
	generate.Flags().StringVar(&format, "format", "png", "png or svg")
	generate.Flags().StringVar(&output, "output", "", "New output file; never overwrite an existing file")
	_ = generate.MarkFlagRequired("url")
	_ = generate.MarkFlagRequired("output")
	var migrationOutput, sourceID string
	migration := &cobra.Command{Use: "migrate-cloud", Short: "Export historical campaigns from a stopped Go database for Cloud", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		path := filepath.Join(directory, "library.db")
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return fault.Configuration
		}
		db, e := bbolt.Open(path, 0600, &bbolt.Options{ReadOnly: true, Timeout: time.Second})
		if e != nil {
			return fault.Configuration
		}
		defer db.Close()
		data, e := campaigns.Migration(db, sourceID)
		if e != nil {
			return e
		}
		if e = writeImage(migrationOutput, data); e != nil {
			return e
		}
		_, e = fmt.Fprintln(cmd.OutOrStdout(), "Historical migration file created. Upload it in Cloud → Go migration. Protect this participant-data file; no active authority or transport secrets are included.")
		return e
	}}
	migration.Flags().StringVar(&migrationOutput, "output", "", "New private JSON output file; never overwrite")
	migration.Flags().StringVar(&sourceID, "source-id", "", "Stable installation UUID for an older database without a migration identity")
	_ = migration.MarkFlagRequired("output")
	root.AddCommand(init, serverCmd, generate, migration, &cobra.Command{Use: "version", Short: "Print the build version", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), version)
		return err
	}})
	return root
}

func writeImage(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fault.Configuration
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(path)
		return fault.Unavailable
	}
	return nil
}

func serve(cmd *cobra.Command, directory, address, participantAddress, publicURL, version string) error {
	if err := config.ValidateListen(address); err != nil {
		return err
	}
	credential, err := auth.Load(filepath.Join(directory, "admin.token"))
	if err != nil {
		return err
	}
	store, err := library.Open(directory)
	if err != nil {
		return err
	}
	defer store.Close()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fault.Configuration
	}
	defer listener.Close()
	if err = config.ValidateParticipantListen(participantAddress); err != nil {
		return err
	}
	publicListener, err := net.Listen("tcp", participantAddress)
	if err != nil {
		return fault.Configuration
	}
	defer publicListener.Close()
	if publicURL == "" {
		publicURL = "http://" + publicListener.Addr().String()
	}
	service, err := campaigns.New(store.Database(), publicURL)
	if err != nil {
		return err
	}
	if err = service.Recover(); err != nil {
		return err
	}
	publicHandler, err := participant.New(service)
	if err != nil {
		return fault.Configuration
	}
	handler, err := api.New(credential, store, listener.Addr().String(), version, service)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	publicServer := &http.Server{Handler: publicHandler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	finished := make(chan error, 1)
	publicFinished := make(chan error, 1)
	workctx, cancelWork := context.WithCancel(cmd.Context())
	defer cancelWork()
	var workers sync.WaitGroup
	workers.Go(func() { service.Run(workctx) })
	workers.Go(func() { finished <- server.Serve(listener) })
	workers.Go(func() { publicFinished <- publicServer.Serve(publicListener) })
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Local Lure dashboard: http://%s\nCampaign listener: %s\n", listener.Addr(), service.PublicURL)
	var result error
	select {
	case err = <-finished:
		if !errors.Is(err, http.ErrServerClosed) {
			result = fault.Unavailable
		}
	case err = <-publicFinished:
		if !errors.Is(err, http.ErrServerClosed) {
			result = fault.Unavailable
		}
	case <-cmd.Context().Done():
	}
	cancelWork()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err = server.Shutdown(ctx); err != nil {
		_ = server.Close()
		result = fault.Unavailable
	}
	if err = publicServer.Shutdown(ctx); err != nil {
		_ = publicServer.Close()
		result = fault.Unavailable
	}
	workers.Wait()
	return result
}
