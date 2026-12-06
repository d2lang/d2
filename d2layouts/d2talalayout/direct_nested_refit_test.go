package d2talalayout_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMissingLRouteRefitsNestedContainerAndAlignsExternalSibling(t *testing.T) {
	t.Parallel()

	const source = `aws.private.ecs.fargate.nodejs -> aws.rds
aws.public.ec2 -> aws.rds
aws.public.alb -> aws.private.ecs
pc -> aws.cloudfront -> aws.public.alb
pc -> aws.public.ec2: ssh`

	d := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	var awsWidth, pcY int
	foundAWS, foundPC := false, false
	for _, s := range d.Shapes {
		switch s.ID {
		case "aws":
			awsWidth = s.Width
			foundAWS = true
		case "pc":
			pcY = s.Pos.Y
			foundPC = true
		}
	}
	require.True(t, foundAWS && foundPC)
	assert.Less(t, awsWidth, 650, "aws container should refit without 200px dead right margin (was 775)")
	assert.Less(t, pcY, 350, "pc should align near aws.cloudfront/aws.public.ec2 instead of stranding at y=812")

	totalWire := 0.0
	for _, c := range d.Connections {
		for i := 1; i < len(c.Route); i++ {
			totalWire += math.Abs(c.Route[i].X-c.Route[i-1].X) + math.Abs(c.Route[i].Y-c.Route[i-1].Y)
		}
	}
	assert.Less(t, totalWire, 2800.0, "total wire should drop sharply once pc is aligned (was 3528)")
}
