package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/daluz/yak/internal/deps"
	"github.com/daluz/yak/internal/engine"
	"github.com/daluz/yak/internal/eval"
	"github.com/daluz/yak/internal/module"
	"github.com/daluz/yak/internal/render"
	"github.com/daluz/yak/internal/yakspec"
)

func newRenderCommand() *cobra.Command {
	var (
		contexts   []string
		output     string
		automatic  bool
		outputDir  string
		format     string
		keepNull   bool
		strict     bool
		skipChecks bool
		skipCtx    bool
		plainHTTP  bool
	)

	cmd := &cobra.Command{
		Use:   "render PATH",
		Short: "Render a template, a directory or a remote package",
		Long: "Render one .yak template, or the templates beneath a directory or\n" +
			"in a remote package, given as git+https://... or oci://...\n" +
			"A .yakl library can be imported but not rendered, so rendering a\n" +
			"directory skips libraries, and rendering one directly is an error.\n\n" +
			"Context files may be YAML or JSON. They are merged in the order given,\n" +
			"with later files taking precedence, and are available to the template as\n" +
			"$context, $ctx or $$. When the template's yak.pkg names a context file as\n" +
			"hooks.context, that template is evaluated against them and what it\n" +
			"renders is the context instead, unless --skip-package-context is given.\n" +
			"A module of a dependency that names one reads what it renders against\n" +
			"the importer's context. A package's hooks.outputs selects templates\n" +
			"and dependencies to render. Neither hook is itself an output.\n\n" +
			"The output format defaults to YAML. A template named for a format, such\n" +
			"as app.toml.yak, writes that format; naming an output file with a known\n" +
			"extension takes precedence over the template's name, and --format over\n" +
			"both.\n\n" +
			"--automatic-output names the output file after the template: app.toml.yak\n" +
			"yields app.toml, and app.yak yields app.yaml. --output-dir writes the\n" +
			"output file in another directory, creating it if it is missing.\n\n" +
			"A directory writes one file per template, so it needs --output-dir or\n" +
			"--automatic-output: the files go beside their templates, or into the same\n" +
			"tree beneath --output-dir. Hidden files and directories are skipped, and\n" +
			"nothing is written unless every template renders.\n\n" +
			"A document that evaluates to null, such as one holding nothing but\n" +
			"bindings, is left out unless --keep-null-documents is given.\n\n" +
			"Rendering is strict unless --strict=false is given: the same template and\n" +
			"context always render the same output, so modules such as std.random and\n" +
			"std.env are refused, so are imports by file path, and std.files reads only\n" +
			"beneath the directory of the file that calls it.\n\n" +
			"--skip-schema-checks lets every value through the schemas, which then\n" +
			"only fill in defaults.\n\n" +
			"A .yakspec spec file is rendered with yak spec render.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.HasSuffix(args[0], yakspec.Ext) {
				return fmt.Errorf("%s is a spec file; render it with yak spec render", args[0])
			}
			req := renderRequest{contexts: contexts, format: format, keepNull: keepNull, nonStrict: !strict,
				skipChecks: skipChecks, skipCtx: skipCtx}
			if module.IsRemote(args[0]) {
				fetch := deps.Options{Log: cmd.ErrOrStderr(), PlainHTTP: plainHTTP}
				return renderRemote(args[0], req, output, automatic, outputDir, fetch)
			}
			if info, err := os.Stat(args[0]); err == nil && info.IsDir() {
				return renderDir(args[0], req, output, automatic, outputDir)
			}
			opts, err := req.options(args[0], output)
			if err != nil {
				return err
			}
			dest, err := outputPath(args[0], output, automatic, outputDir, opts.Format)
			if err != nil {
				return err
			}
			out, err := req.render(args[0], opts)
			if err != nil {
				return err
			}
			if dest == "" {
				_, err = cmd.OutOrStdout().Write(out)
				return err
			}
			return writeOutput(dest, out, outputDir != "")
		},
	}

	cmd.Flags().StringArrayVarP(&contexts, "context", "c", nil,
		"YAML or JSON file to merge into $context (repeatable; later files win)")
	cmd.Flags().BoolVar(&skipCtx, "skip-package-context", false,
		"read the context files as they are, without the context file of any package")
	cmd.Flags().StringVarP(&output, "output", "o", "",
		"write the rendered output to this file instead of standard output, which - names")
	cmd.Flags().BoolVarP(&automatic, "automatic-output", "O", false,
		"write the rendered output to a file named after the template and its format")
	cmd.Flags().StringVar(&outputDir, "output-dir", "",
		"directory to write the output file in, with --output or --automatic-output")
	cmd.Flags().StringVarP(&format, "format", "f", "",
		"output format: "+render.FormatList()+" (default yaml, or the extension of --output or of the template)")
	cmd.Flags().BoolVar(&keepNull, "keep-null-documents", false,
		"write the documents that evaluated to null instead of leaving them out")
	plainHTTPFlag(cmd, &plainHTTP)
	cmd.Flags().BoolVar(&strict, "strict", true,
		"render deterministically; --strict=false admits std.random, std.env, imports by file path and reading files anywhere")
	cmd.Flags().BoolVar(&skipChecks, "skip-schema-checks", false,
		"fill in the defaults schemas declare without checking any value against them")
	cmd.MarkFlagsMutuallyExclusive("output", "automatic-output")

	return cmd
}

// renderOptions picks the output format: the flag if it was given, otherwise
// the extension of the output file, otherwise the one the template is named
// for, otherwise YAML.
func renderOptions(format, template, output string) (render.Options, error) {
	opts := render.DefaultOptions()
	if format != "" {
		f, err := render.ParseFormat(format)
		if err != nil {
			return opts, err
		}
		opts.Format = f
		return opts, nil
	}
	if output != "" && output != "-" {
		if f, ok := render.FormatForFile(output); ok {
			opts.Format = f
			return opts, nil
		}
	}
	if f, ok := render.FormatForFile(templateStem(template)); ok {
		opts.Format = f
	}
	return opts, nil
}

// outputPath resolves where the rendered output goes, returning the empty
// string for standard output.
func outputPath(template, output string, automatic bool, dir string, f render.Format) (string, error) {
	dest := output
	if dest == "-" {
		dest = ""
	}
	if automatic {
		stem := templateStem(template)
		if stem == "" {
			return "", fmt.Errorf("--automatic-output needs a %s template, but got %q", module.Ext, template)
		}
		if dir != "" {
			// The directory says where the file goes, so only the name
			// the template gave it is kept.
			stem = filepath.Base(stem)
		}
		dest = outputName(stem, f)
	}
	if dir == "" {
		return dest, nil
	}
	if output == "-" {
		return "", errors.New("--output-dir cannot hold standard output")
	}
	if dest == "" {
		return "", errors.New("--output-dir needs --output or --automatic-output")
	}
	if filepath.IsAbs(dest) {
		return "", fmt.Errorf("--output-dir cannot hold the absolute path %q", dest)
	}
	return filepath.Join(dir, dest), nil
}

// outputName names the file that the template whose name without .yak is
// stem writes in format f.
func outputName(stem string, f render.Format) string {
	// A template named for a format carries the extension that names it,
	// but the format actually written is what the file is named for, so
	// that -f json on app.toml.yak yields app.json.
	if _, ok := render.FormatForFile(stem); ok {
		stem = strings.TrimSuffix(stem, filepath.Ext(stem))
	}
	return stem + "." + f.String()
}

// renderRequest holds what every template one command renders has in
// common.
type renderRequest struct {
	contexts []string
	// context, when set, is the context itself, and contexts is not read.
	context    eval.Value
	entered    *module.Contexts
	format     string
	keepNull   bool
	nonStrict  bool
	skipChecks bool
	skipCtx    bool
}

func (r renderRequest) options(template, output string) (render.Options, error) {
	opts, err := renderOptions(r.format, template, output)
	opts.KeepNullDocuments = r.keepNull
	return opts, err
}

// render renders a template into memory, so that a failure midway through
// evaluation never leaves a half-written file behind.
func (r renderRequest) render(template string, opts render.Options) ([]byte, error) {
	var buf bytes.Buffer
	err := engine.Template(engine.TemplateRequest{
		Path:               template,
		ContextPaths:       r.contexts,
		Context:            r.context,
		Entered:            r.entered,
		SkipPackageContext: r.skipCtx,
		Out:                &buf,
		Options:            opts,
		NonStrict:          r.nonStrict,
		SkipChecks:         r.skipChecks,
	})
	return buf.Bytes(), err
}

// renderDir renders the directory in place or beneath outputDir.
func renderDir(dir string, req renderRequest, output string, automatic bool, outputDir string) error {
	if output != "" {
		return fmt.Errorf("--output names one file, but the directory %s writes one per template; use --output-dir or --automatic-output", dir)
	}
	if !automatic && outputDir == "" {
		return fmt.Errorf("the directory %s writes one file per template; give --output-dir or --automatic-output", dir)
	}
	base := dir
	if outputDir != "" {
		base = outputDir
	}
	batch := newBatch(base)
	if err := batch.tree(req, dir, ""); err != nil {
		return err
	}
	return batch.write()
}

// A batch holds every output of a directory or spec until all have rendered.
type renderBatch struct {
	root    string
	writers map[string]string
	sources []string
	files   []rendered
	active  map[string]bool
}

func newBatch(root string) *renderBatch {
	return &renderBatch{root: root, writers: map[string]string{}, active: map[string]bool{}}
}

func (b *renderBatch) add(r renderRequest, dir, base, rel, output string) error {
	template := filepath.Join(dir, rel)
	opts, err := r.options(template, output)
	if err != nil {
		return err
	}
	if output == "" {
		output = outputName(templateStem(rel), opts.Format)
	}
	dest := filepath.Join(base, output)
	if other, ok := b.writers[dest]; ok {
		return fmt.Errorf("%s and %s would both write %s", other, template, filepath.Join(b.root, dest))
	}
	b.writers[dest] = template
	out, err := r.render(template, opts)
	if err != nil {
		return err
	}
	b.files = append(b.files, rendered{dest, out})
	return nil
}

// rendered is the output of one template and the file it goes to.
type rendered struct {
	dest string
	out  []byte
}

func (b *renderBatch) write() error {
	if len(b.files) == 0 {
		return nil
	}
	var sources []fs.FileInfo
	for _, path := range b.sources {
		if path == "" {
			continue
		}
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		sources = append(sources, info)
	}
	for _, file := range b.files {
		for dir := filepath.Dir(file.dest); dir != "."; dir = filepath.Dir(dir) {
			if _, ok := b.writers[dir]; ok {
				return fmt.Errorf("%s would be both a file and a directory", filepath.Join(b.root, dir))
			}
		}
		dest := filepath.Join(b.root, file.dest)
		info, err := os.Stat(dest)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, source := range sources {
			if os.SameFile(info, source) {
				return fmt.Errorf("%s would overwrite source %s", dest, source.Name())
			}
		}
	}
	if err := os.MkdirAll(b.root, 0o755); err != nil {
		return fmt.Errorf("creating output directory: %w", err)
	}
	root, err := os.OpenRoot(b.root)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, r := range b.files {
		if err := root.MkdirAll(filepath.Dir(r.dest), 0o755); err != nil {
			return fmt.Errorf("creating output directory: %w", err)
		}
		if err := root.WriteFile(r.dest, r.out, 0o644); err != nil {
			return fmt.Errorf("writing output: %w", err)
		}
	}
	return nil
}

// renderRemote fetches the remote package ref names, with what it depends
// on, and renders it into outputDir.
func renderRemote(ref string, req renderRequest, output string, automatic bool, outputDir string, fetch deps.Options) error {
	if output != "" || automatic || outputDir == "" {
		return fmt.Errorf("the remote package %s writes one file per template; give --output-dir, without --output or --automatic-output", ref)
	}
	tmp, err := os.MkdirTemp("", "yak-render-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dir, err := fetchRemote(ref, tmp, fetch)
	if err != nil {
		return err
	}
	return renderDir(dir, req, "", false, outputDir)
}

// fetchRemote fetches the remote package ref names, with what it depends
// on, into tmp, and answers its directory.
func fetchRemote(ref, tmp string, fetch deps.Options) (string, error) {
	src, err := module.ParseSource(ref)
	if err != nil {
		return "", err
	}
	dir, err := deps.Fetch(src, tmp, fetch)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%s names no directory of its repository", ref)
	}
	return dir, nil
}

// walkSources skips hidden paths and the vendor directory of a package.
func walkSources(dir string, visit func(string, fs.DirEntry) error) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path != dir && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() && d.Name() == module.VendorDir {
			if _, err := os.Stat(filepath.Join(filepath.Dir(path), module.PkgFile)); err == nil {
				return filepath.SkipDir
			}
		}
		return visit(path, d)
	})
}

// modulesAt answers path, or the templates and libraries beneath it when it is
// a directory.
func modulesAt(path string) ([]string, error) {
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return []string{path}, nil
	}
	var files []string
	err := walkSources(path, func(file string, d fs.DirEntry) error {
		ext := filepath.Ext(file)
		if !d.IsDir() && (ext == module.Ext || ext == module.ExtLibrary) {
			files = append(files, file)
		}
		return nil
	})
	if err == nil && len(files) == 0 {
		err = fmt.Errorf("no %s templates or %s libraries beneath %s", module.Ext, module.ExtLibrary, path)
	}
	return files, err
}

// readInput reads the file at path, or standard input for "-", and answers
// the name to report it by.
func readInput(cmd *cobra.Command, path string) (string, []byte, error) {
	if path == "-" {
		src, err := io.ReadAll(cmd.InOrStdin())
		return "<stdin>", src, err
	}
	src, err := os.ReadFile(path)
	return path, src, err
}

// writeOutput writes out to dest, creating its directory first when mkdir is
// set.
func writeOutput(dest string, out []byte, mkdir bool) error {
	if mkdir {
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return fmt.Errorf("creating output directory: %w", err)
		}
	}
	if err := os.WriteFile(dest, out, 0o644); err != nil {
		return fmt.Errorf("writing output: %w", err)
	}
	return nil
}

// templateStem returns a template's name without its .yak extension, or the
// empty string when it is not a template file at all, standard input
// included.
func templateStem(template string) string {
	if !strings.HasSuffix(template, module.Ext) {
		return ""
	}
	return strings.TrimSuffix(template, module.Ext)
}
