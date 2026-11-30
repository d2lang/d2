package d2ir

import (
	"bytes"
	"encoding/json"

	"github.com/d2lang/d2/d2ast"
)

func marshalJSONUnescaped(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func (f Field) MarshalJSON() ([]byte, error) {
	return marshalJSONUnescaped(struct {
		Name       d2ast.String      `json:"name"`
		Primary    *Scalar           `json:"primary,omitempty"`
		Composite  Composite         `json:"composite,omitempty"`
		References []*FieldReference `json:"references,omitempty"`
	}{
		Name:       f.Name,
		Primary:    f.primary,
		Composite:  f.Composite,
		References: f.References,
	})
}

func (e Edge) MarshalJSON() ([]byte, error) {
	return marshalJSONUnescaped(struct {
		ID         *EdgeID          `json:"edge_id"`
		Primary    *Scalar          `json:"primary,omitempty"`
		Map        *Map             `json:"map,omitempty"`
		References []*EdgeReference `json:"references,omitempty"`
	}{
		ID:         e.ID,
		Primary:    e.primary,
		Map:        e.map_,
		References: e.References,
	})
}

func (fr FieldReference) MarshalJSON() ([]byte, error) {
	return marshalJSONUnescaped(struct {
		String        d2ast.String   `json:"string"`
		KeyPath       *d2ast.KeyPath `json:"key_path"`
		Context       *RefContext    `json:"context"`
		DueToGlob     bool           `json:"due_to_glob"`
		DueToLazyGlob bool           `json:"due_to_lazy_glob"`
	}{
		String:        fr.String,
		KeyPath:       fr.KeyPath,
		Context:       fr.context,
		DueToGlob:     fr.dueToGlob,
		DueToLazyGlob: fr.dueToLazyGlob,
	})
}

func (er EdgeReference) MarshalJSON() ([]byte, error) {
	return marshalJSONUnescaped(struct {
		Context       *RefContext `json:"context"`
		DueToGlob     bool        `json:"due_to_glob"`
		DueToLazyGlob bool        `json:"due_to_lazy_glob"`
	}{
		Context:       er.context,
		DueToGlob:     er.dueToGlob,
		DueToLazyGlob: er.dueToLazyGlob,
	})
}
