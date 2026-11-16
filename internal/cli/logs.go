package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/JoshJancula/noppler/internal/applog"
	"github.com/JoshJancula/noppler/internal/paths"
	"github.com/spf13/cobra"
)

func logsCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "logs",
		Short: "Show or export diagnostic logs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.AddCommand(logsPathCommand())
	root.AddCommand(logsShowCommand())
	root.AddCommand(logsExportCommand())
	return root
}

func logsPathCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "path",
		Short: "Print the log directory",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), paths.LogDir(os.Getenv, ""))
			return err
		},
	}
}

func logsShowCommand() *cobra.Command {
	var lines int
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Print the end of the main log file",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path := filepath.Join(paths.LogDir(os.Getenv, ""), "noppler.log")
			b, err := os.ReadFile(path)
			if err != nil {
				if os.IsNotExist(err) {
					return fmt.Errorf("no log file at %s", path)
				}
				return err
			}
			text := string(b)
			if lines > 0 {
				text = tailLines(text, lines)
			}
			_, err = io.WriteString(cmd.OutOrStdout(), text)
			if err == nil && len(text) > 0 && text[len(text)-1] != '\n' {
				_, err = fmt.Fprintln(cmd.OutOrStdout())
			}
			return err
		},
	}
	cmd.Flags().IntVarP(&lines, "lines", "n", 200, "max lines to print (0 = all)")
	return cmd
}

func logsExportCommand() *cobra.Command {
	var dest string
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write a zip of log files for debugging",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			logDir := paths.LogDir(os.Getenv, "")
			if dest == "" {
				dest = filepath.Join(".", applog.DefaultExportName(time.Now()))
			}
			if err := applog.ExportZip(logDir, dest); err != nil {
				return err
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", dest)
			return err
		},
	}
	cmd.Flags().StringVarP(&dest, "output", "o", "", "destination zip path")
	return cmd
}

func tailLines(s string, n int) string {
	if n <= 0 || s == "" {
		return s
	}
	// Walk backward counting newlines.
	count := 0
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '\n' {
			count++
			if count > n {
				return s[i+1:]
			}
		}
	}
	return s
}
