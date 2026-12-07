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
	posY := make(map[string]int, len(d.Shapes))
	var awsWidth int
	foundAWS := false
	for _, s := range d.Shapes {
		posY[s.ID] = s.Pos.Y
		if s.ID == "aws" {
			awsWidth = s.Width
			foundAWS = true
		}
	}
	require.True(t, foundAWS)
	for _, id := range []string{"pc", "aws.cloudfront", "aws.public.alb", "aws.public.ec2", "aws.rds"} {
		_, ok := posY[id]
		require.Truef(t, ok, "missing shape %s", id)
	}
	assert.Less(t, awsWidth, 650, "aws container should refit without 200px dead right margin (was 775)")
	assert.Less(t, posY["pc"], 350, "pc should align near aws.cloudfront/aws.public.ec2 instead of stranding at y=812")
	assert.Less(t, posY["aws.cloudfront"], posY["aws.public.alb"], "aws.cloudfront -> aws.public.alb should flow downward")
	assert.Less(t, posY["aws.public.alb"], posY["aws.rds"], "aws.public.alb -> aws.rds should flow downward")
	assert.Less(t, posY["aws.public.ec2"], posY["aws.rds"], "aws.public.ec2 -> aws.rds should flow downward")

	totalWire := 0.0
	for _, c := range d.Connections {
		for i := 1; i < len(c.Route); i++ {
			totalWire += math.Abs(c.Route[i].X-c.Route[i-1].X) + math.Abs(c.Route[i].Y-c.Route[i-1].Y)
		}
	}
	assert.Less(t, totalWire, 2800.0, "total wire should drop sharply once pc is aligned (was 3528)")
}
