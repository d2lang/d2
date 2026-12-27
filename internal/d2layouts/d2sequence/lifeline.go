package d2sequence

import (
	"hash/fnv"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2graph"
)

// Older diagram data identifies spans and messages by their stacking order.
const (
	SPAN_Z_INDEX    = 2
	MESSAGE_Z_INDEX = 4
)

const lifelineEndSuffix = "-lifeline-end"

// LifelineEndID returns the synthetic endpoint ID for an actor's lifeline.
// The hash is formatted as an unsigned 32-bit value so the ID is stable across
// architectures.
func LifelineEndID(actorID string) string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(actorID + lifelineEndSuffix))
	return actorID + lifelineEndSuffix + "-" + strconv.FormatUint(uint64(hash.Sum32()), 10)
}

// IsLifelineEnd reports whether obj is a synthetic sequence-diagram lifeline
// endpoint.
func IsLifelineEnd(obj *d2graph.Object) bool {
	// lifeline ends only have ID and no graph parent or box set
	if obj == nil || obj.Graph != nil || obj.Parent != nil || obj.Box != nil {
		return false
	}
	marker := lifelineEndSuffix + "-"
	markerIndex := strings.LastIndex(obj.ID, marker)
	if markerIndex < 0 {
		return false
	}
	return obj.ID == LifelineEndID(obj.ID[:markerIndex])
}
