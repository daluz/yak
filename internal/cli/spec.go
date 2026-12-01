package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/daluz/yak/internal/deps"
	"github.com/daluz/yak/internal/module"
	"github.com/daluz/yak/internal/yakspec"
)

func newSpecCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "spec",
		Short: "Work with .yakspec files, that consolidate context and templates",
		Long: "A .yakspec spec file names the packages to render, the context and the\n" +
			"options they are rendered with.",
	}
	cmd.AddCommand(newSpecInitCommand(), newSpecRenderCommand())
	return cmd
}

func newSpecRenderCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "render FILE.yakspec",
		Short: "Render the packages a spec file names",
		Long: "Render every package the spec file names, local or remote, against its\n" +
			"context, each beneath a directory named for the package in the spec\n" +
			"file's output. The spec file sets every option itself, so there are no\n" +
			"flags.\n\n" +
			"The spec file is evaluated outside strict mode against an empty context;\n" +
			"the packages render in strict mode unless it sets strict: false. Two\n" +
			"templates that would write the same file are an error, and nothing is\n" +
			"written unless every template renders.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return renderSpec(args[0], cmd.ErrOrStderr())
		},
	}
}

func newSpecInitCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "init [FILE.yakspec]",
		Short: "Write a spec file to start from",
		Long: "Write FILE.yakspec, or " + yakspec.DefaultFile + " in the current directory, as an example\n" +
			"spec file to edit. It refuses a file that exists, and a directory inside a\n" +
			"package, since a spec file belongs to none.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := yakspec.DefaultFile
			if len(args) == 1 {
				path = args[0]
			}
			return yakspec.Init(path)
		},
	}
}

// renderSpec renders the packages the spec file at path names, each
// against its context and beneath the directory named for it.
func renderSpec(path string, log io.Writer) error {
	spec, err := yakspec.Load(path)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "yak-render-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	req := renderRequest{format: spec.Format, keepNull: spec.KeepNullDocuments, nonStrict: spec.NonStrict,
		skipChecks: spec.SkipSchemaChecks, skipCtx: spec.SkipPackageContext}
	fetch := deps.Options{Log: log, PlainHTTP: spec.PlainHTTP}
	var all []rendered
	writers := map[string]string{}
	for i, p := range spec.Packages {
		dir := p.Source
		if module.IsRemote(dir) {
			if dir, err = fetchRemote(dir, filepath.Join(tmp, strconv.Itoa(i)), fetch); err != nil {
				return err
			}
		}
		pkg, err := module.ReadPackage(dir)
		if err == nil && pkg == nil {
			err = fmt.Errorf("%s is not a package: it has no %s", dir, module.PkgFile)
		}
		if err != nil {
			return err
		}
		templates, err := templatesIn(dir)
		if err != nil {
			return err
		}
		if len(templates) == 0 {
			return fmt.Errorf("no %s templates beneath %s", module.Ext, dir)
		}
		req.context = p.Context
		out, err := req.renderTree(dir, templates, filepath.Join(spec.Output, pkg.Name), writers)
		if err != nil {
			return err
		}
		all = append(all, out...)
	}
	return writeAll(all)
}
