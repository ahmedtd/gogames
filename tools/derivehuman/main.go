// Command derivehuman derives a standard human mesh from turntable reference
// photos by fitting the MakeHuman hm08 base mesh to each subject's
// silhouettes and averaging the fitted rest-pose meshes.
//
// The reference directory holds one folder per photo set, named
// "<subject>-<pose>" (for example set3-a and set3-t: the same person in an
// A-pose and a T-pose) or just "<subject>". Sets of one subject are fitted
// together: one body shape, with cameras and arm pose per set.
//
//	derivehuman preview -out dir
//	derivehuman segment -photos ~/project/female-a-t-poses -subjects set1 -out dir
//	derivehuman fit     -photos ... -out dir [-subjects set1,set3]
//	derivehuman average -out dir
//
// fit writes dir/<subject>/fit.json, rest.obj and overlay images; average
// combines every fit under dir into dir/standard-female.obj.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	mh "github.com/ahmedtd/gogames/lib/makehuman"
)

func usage() {
	fmt.Fprintf(os.Stderr, "usage: derivehuman preview|segment|fit|average [flags]\n")
	os.Exit(2)
}

type common struct {
	photos, mhdata, out, subjects string
	res, workers                  int
	refine                        int
	smooth                        float64
	exclude                       string
}

func (c *common) register(fs *flag.FlagSet) {
	home, _ := os.UserHomeDir()
	fs.StringVar(&c.photos, "photos", filepath.Join(home, "project", "female-a-t-poses"), "directory of photo set folders")
	fs.StringVar(&c.mhdata, "mhdata", "", "MakeHuman data directory (default: the repo's third_party/makehuman/data)")
	fs.StringVar(&c.out, "out", "", "output directory (required)")
	fs.StringVar(&c.subjects, "subjects", "", "comma-separated subjects to process (default all)")
	fs.IntVar(&c.res, "res", 480, "working image height in pixels")
	fs.IntVar(&c.refine, "refine", 8, "free-form refinement iterations (0 for MakeHuman controls only)")
	fs.Float64Var(&c.smooth, "smooth", 20, "free-form bending stiffness relative to the silhouette data")
	fs.StringVar(&c.exclude, "exclude", "", "average: comma-separated subjects to leave out")
	// Half the cores: an all-core loop has made this machine unresponsive.
	fs.IntVar(&c.workers, "workers", max(1, runtime.NumCPU()/2), "parallel workers")
}

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	var c common
	c.register(fs)
	fs.Parse(args)
	if c.out == "" {
		log.Fatal("-out is required")
	}
	runtime.GOMAXPROCS(c.workers)
	var err error
	switch cmd {
	case "preview":
		err = runPreview(&c)
	case "segment":
		err = runSegment(&c)
	case "fit":
		err = runFit(&c)
	case "average":
		err = runAverage(&c)
	default:
		usage()
	}
	if err != nil {
		log.Fatal(err)
	}
}

// Subject is one person: one or more photo sets.
type Subject struct {
	Name string
	Sets []string // folder names
}

// listSubjects groups the set folders under dir by subject.
func listSubjects(dir, filter string) ([]Subject, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var want map[string]bool
	if filter != "" {
		want = map[string]bool{}
		for _, s := range strings.Split(filter, ",") {
			want[strings.TrimSpace(s)] = true
		}
	}
	bySubj := map[string][]string{}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		subj := e.Name()
		if i := strings.LastIndex(subj, "-"); i > 0 {
			subj = subj[:i]
		}
		if want != nil && !want[subj] {
			continue
		}
		bySubj[subj] = append(bySubj[subj], e.Name())
	}
	var out []Subject
	for s, sets := range bySubj {
		slices.Sort(sets)
		out = append(out, Subject{Name: s, Sets: sets})
	}
	slices.SortFunc(out, func(a, b Subject) int {
		if naturalLess(a.Name, b.Name) {
			return -1
		}
		if naturalLess(b.Name, a.Name) {
			return 1
		}
		return 0
	})
	return out, nil
}

func loadModel(c *common) (*mh.Model, error) {
	if c.mhdata == "" {
		d, err := mh.FindDataDir()
		if err != nil {
			return nil, err
		}
		c.mhdata = d
	}
	m, err := mh.Load(c.mhdata)
	if err != nil {
		return nil, fmt.Errorf("loading MakeHuman data from %s: %w", c.mhdata, err)
	}
	return m, nil
}
