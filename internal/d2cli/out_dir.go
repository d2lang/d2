package d2cli

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/d2lang/util-go/xmain"
)

type outDirJob struct {
	inputPath  string
	outputPath string
}

// planOutDir maps each input of d2 --out-dir to an output file in outDir that
// is named after the input file, or after the directory for a directory input.
// It checks the whole batch before anything is written: no output may alias
// an input or another output, including through symlinks, hard links, case
// folding or Unicode normalization.
func planOutDir(ms *xmain.State, outDir, outFormat string, args []string) (exportExtension, []outDirJob, error) {
	ext, ok := STDOUT_FORMAT_MAP[strings.ToLower(outFormat)]
	if !ok {
		return "", nil, xmain.UsageErrorf("--out-format: %s is not a supported format. Supported formats are: %s", outFormat, strings.Join(SUPPORTED_STDOUT_FORMATS, ", "))
	}
	outDir = ms.AbsPath(outDir)
	if d, err := os.Stat(outDir); err == nil && !d.IsDir() {
		return "", nil, xmain.UsageErrorf("--out-dir %s is not a directory", ms.HumanPath(outDir))
	}
	jobs := make([]outDirJob, 0, len(args))
	for _, arg := range args {
		if arg == "-" {
			return "", nil, xmain.UsageErrorf("--out-dir cannot read input from stdin")
		}
		inputPath := ms.AbsPath(arg)
		var outputName string
		if d, err := os.Stat(inputPath); err == nil && d.IsDir() {
			// A directory is named in full: site.v1/ becomes site.v1.svg.
			outputName = filepath.Base(inputPath) + string(ext)
			inputPath = filepath.Join(inputPath, "index.d2")
		} else {
			outputName = renameExt(filepath.Base(inputPath), string(ext))
		}
		jobs = append(jobs, outDirJob{inputPath: inputPath, outputPath: filepath.Join(outDir, outputName)})
	}
	if err := checkOutDirCollisions(ms, jobs); err != nil {
		return "", nil, err
	}
	return ext, jobs, nil
}

type outDirPath struct {
	path string
	keys []string
	info os.FileInfo
}

func newOutDirPath(path string) outDirPath {
	p := outDirPath{path: path}
	p.keys = append(p.keys, boardOutputCollisionKey(path))
	if resolved := resolveOutDirPath(path, 0); resolved != path {
		p.keys = append(p.keys, boardOutputCollisionKey(resolved))
	}
	if info, err := os.Stat(path); err == nil {
		p.info = info
	}
	return p
}

func (p outDirPath) aliases(other outDirPath) bool {
	for _, k := range p.keys {
		for _, o := range other.keys {
			if k == o {
				return true
			}
		}
	}
	return p.info != nil && other.info != nil && os.SameFile(p.info, other.info)
}

// checkOutDirCollisions compares every output against every input and every
// other output so that a colliding batch is rejected before rendering.
func checkOutDirCollisions(ms *xmain.State, jobs []outDirJob) error {
	inputs := make([]outDirPath, len(jobs))
	outputs := make([]outDirPath, len(jobs))
	boardRoots := make([]outDirPath, len(jobs))
	for i, job := range jobs {
		inputs[i] = newOutDirPath(job.inputPath)
		outputs[i] = newOutDirPath(job.outputPath)
		// A diagram with several boards is written into a directory named
		// after the output without its extension.
		root, _ := splitBoardOutputPath(job.outputPath)
		boardRoots[i] = newOutDirPath(root)
	}
	for i, out := range outputs {
		for j, in := range inputs {
			if out.aliases(in) {
				if i == j {
					return xmain.UsageErrorf("input and output refer to the same file: %s", ms.HumanPath(jobs[j].inputPath))
				}
				return xmain.UsageErrorf("output %s of %s would overwrite input %s", ms.HumanPath(jobs[i].outputPath), ms.HumanPath(jobs[i].inputPath), ms.HumanPath(jobs[j].inputPath))
			}
		}
		for j := i + 1; j < len(outputs); j++ {
			if out.aliases(outputs[j]) {
				return xmain.UsageErrorf("%s and %s would both be written to %s", ms.HumanPath(jobs[i].inputPath), ms.HumanPath(jobs[j].inputPath), ms.HumanPath(jobs[j].outputPath))
			}
		}
		for j, root := range boardRoots {
			if i != j && out.aliases(root) {
				return xmain.UsageErrorf("%s and %s would both be written to %s", ms.HumanPath(jobs[i].inputPath), ms.HumanPath(jobs[j].inputPath), ms.HumanPath(jobs[i].outputPath))
			}
		}
	}
	return nil
}

// resolveOutDirPath follows symlinks in path, including a final symlink whose
// target does not exist yet, since the output writer follows it.
func resolveOutDirPath(path string, depth int) string {
	if depth > 40 {
		return path
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	parent := filepath.Dir(path)
	if parent != path {
		path = filepath.Join(resolveOutDirPath(parent, depth+1), filepath.Base(path))
	}
	target, err := os.Readlink(path)
	if err != nil {
		return path
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return resolveOutDirPath(target, depth+1)
}
