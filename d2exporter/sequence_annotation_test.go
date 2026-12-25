package d2exporter_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2target"
)

func TestSequenceCaptionLinkMarksLikeAnnotation(t *testing.T) {
	const script = `layout: sequence
shop: Shop
back: Back office {shape: actor-group; bank: Bank}
shop -> back.bank.job: Charge
shop.note: Retry later {shape: page}
`
	want := map[string]string{
		"shop": d2target.AnnotationCircle, "back.bank": d2target.AnnotationCircle, "back": d2target.AnnotationBrace,
	}
	for _, annotations := range []string{
		"shop.annotation: one; back.bank.annotation: two; back.annotation: three",
		"annotation: |md [one](shop) [two](back.bank) [three](back) |",
	} {
		d, err := compile(t.Context(), script+annotations)
		require.NoError(t, err)
		marks := map[string]string{}
		for _, s := range d.Shapes {
			if s.Annotation != nil {
				marks[s.ID] = s.Annotation.Shape
			}
		}
		require.Equal(t, want, marks, annotations)
	}
}
