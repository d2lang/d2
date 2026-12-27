package d2talalayout_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/lib/label"
)

func TestNestedIconContainersAvoidFourSidedPaddingBloatAndKeepTopCenterTitles(t *testing.T) {
	t.Parallel()

	const source = `vpc: VPC 1 10.1.0.0./16 {
  icon: https://example.org/vpc.svg
  az: Availability Zone A {
    firewall: Firewall Subnet A {
      icon: https://example.org/firewall.svg
      ec2: EC2 Instance {
        icon: https://example.org/ec2.svg
      }
    }
  }
}`

	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	byID := make(map[string]int, len(d.Shapes))
	for i, s := range d.Shapes {
		byID[s.ID] = i
	}
	for _, id := range []string{"vpc", "vpc.az", "vpc.az.firewall", "vpc.az.firewall.ec2"} {
		_, ok := byID[id]
		require.Truef(t, ok, "missing shape %s", id)
	}
	vpc := d.Shapes[byID["vpc"]]
	az := d.Shapes[byID["vpc.az"]]
	fw := d.Shapes[byID["vpc.az.firewall"]]

	// Before directional icon padding, three nested layers inflated to 578x550.
	assert.LessOrEqual(t, vpc.Width, 530, "nested icon containers should not inflate width with 4-sided 74px padding")
	assert.LessOrEqual(t, vpc.Height, 490, "nested icon containers should not inflate height with 4-sided 74px padding")

	assert.Equal(t, label.InsideTopLeft.String(), vpc.IconPosition, "vpc icon should take InsideTopLeft")
	assert.Equal(t, label.InsideTopCenter.String(), vpc.LabelPosition, "vpc title should keep InsideTopCenter instead of ejecting outside")
	assert.Equal(t, label.InsideTopCenter.String(), az.LabelPosition, "az title should keep InsideTopCenter")
	assert.Equal(t, label.InsideTopLeft.String(), fw.IconPosition, "firewall icon should take InsideTopLeft")
	assert.False(t, label.FromString(fw.LabelPosition).IsOutside(), "firewall title should stay inside without overlapping the top-left icon")
}

func TestParallelogramContainersKeepCenteredTitlesWithoutRightOverhang(t *testing.T) {
	t.Parallel()

	const source = `layout: grid {columns: 1; flow: column}
panel: Case Management {
  siem: SIEM {
    shape: parallelogram
    style.font-size: 40
    a: Sentinel { width: 120; height: 80 }
  }
  crimes: Cyber Crimes {
    shape: parallelogram
    style.font-size: 40
    b: NCFTA { width: 120; height: 80 }
  }
}`

	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	seen := 0
	for _, s := range d.Shapes {
		if s.ID == "panel.siem" || s.ID == "panel.crimes" {
			seen++
			assert.NotEqual(t, label.OutsideTopRight.String(), s.LabelPosition,
				"parallelogram %s should not pick right-overhanging OutsideTopRight ahead of centered slots", s.ID)
			assert.Contains(t, []string{
				label.InsideTopCenter.String(),
				label.OutsideTopCenter.String(),
				label.InsideBottomCenter.String(),
				label.OutsideBottomCenter.String(),
			}, s.LabelPosition, "parallelogram %s should prefer a centered title slot", s.ID)
		}
	}
	assert.Equal(t, 2, seen, "expected both panel.siem and panel.crimes shapes in compiled diagram")
}
