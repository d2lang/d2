package d2talalayout

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestLeafBankPipelineReducesCrossingsOnMultiStageETL(t *testing.T) {
	const src = `
raw_tables: {
  curia_medstar_raw: {
    shape: cylinder
  }
}
intermediate_tables: {
  curia_data_lake: {
    shape: cylinder
  }
}
custom_jobs: {
  shape: square
}

raw_tables.curia_medstar_raw.diagnoses -> custom_jobs.MedstarDiagnoses
raw_tables.curia_medstar_raw.diagnoses -> custom_jobs.MedstarEncounters
custom_jobs.MedstarEncounters -> intermediate_tables.curia_data_lake.claim_facility
custom_jobs.MedstarEncounters -> intermediate_tables.curia_data_lake.claim
custom_jobs.MedstarEncounters -> intermediate_tables.curia_data_lake.claim_provider
custom_jobs.MedstarEncounters -> intermediate_tables.curia_data_lake.claim_types
custom_jobs.MedstarEncounters -> intermediate_tables.curia_data_lake.code_feed
raw_tables.curia_medstar_raw.encounters -> custom_jobs.MedstarEncounters
raw_tables.curia_medstar_raw.encounter_local_addrs -> custom_jobs.MedstarEncounters
custom_jobs.MedstarLab -> intermediate_tables.curia_data_lake.observation
raw_tables.curia_medstar_raw.labs -> custom_jobs.MedstarLab
raw_tables.curia_medstar_raw.patients -> custom_jobs.MedstarPatientIngest
raw_tables.curia_medstar_raw.patients -> custom_jobs.MedstarLab
custom_jobs.MedstarMedicalRecords -> intermediate_tables.curia_data_lake.observation
raw_tables.curia_medstar_raw.medical_records -> custom_jobs.MedstarMedicalRecords
custom_jobs.MedstarPatientIngest -> intermediate_tables.curia_data_lake.demographics_dynamic_lock_box
custom_jobs.MedstarPatientIngest -> intermediate_tables.curia_data_lake.demographics_static_lock_box
raw_tables.curia_medstar_raw.patient_addrs -> custom_jobs.MedstarPatientIngest
custom_jobs.MedstarVitals -> intermediate_tables.curia_data_lake.observation
raw_tables.curia_medstar_raw.vitals -> custom_jobs.MedstarVitals
`
	ctx := t.Context()
	g, _, err := d2compiler.Compile("", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	in, err := newSeedInput(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	best, err := runLocalSeeds(ctx, in, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !hierarchy.HasLeafBankPipeline(best.graph) {
		t.Fatal("expected 3-stage ETL graph to match HasLeafBankPipeline")
	}

	prior, err := quality.Inspect(ctx, best.graph)
	if err != nil {
		t.Fatal(err)
	}
	trial, err := engine.LeafBankPipelineCandidate(ctx, best.graph)
	if err != nil {
		t.Fatalf("LeafBankPipelineCandidate failed: %v", err)
	}
	if trial == best.graph {
		t.Fatal("expected LeafBankPipelineCandidate to return a new laid-out graph")
	}
	cur, err := quality.Inspect(ctx, trial)
	if err != nil {
		t.Fatal(err)
	}
	if cur.NodeOverlaps > 0 || cur.RouteObstructions > 0 || cur.TextOcclusions > 0 {
		t.Fatalf("leaf-bank candidate introduced geometric defects: %+v", cur)
	}
	if cur.Crossings >= prior.Crossings || cur.InteriorCrossings >= prior.InteriorCrossings {
		t.Fatalf("expected strict crossing reduction: prior=%+v trial=%+v", prior, cur)
	}
	if cur.Crossings > 6 || cur.InteriorCrossings > 4 {
		t.Fatalf("expected near-planar routed pipeline (Crossings<=6, InteriorCrossings<=4), got %+v", cur)
	}

	refined, err := considerParallelBands(ctx, g, in, best)
	if err != nil {
		t.Fatal(err)
	}
	if refined.graph == best.graph {
		t.Fatal("expected considerParallelBands to adopt the leaf-bank pipeline candidate")
	}
}
