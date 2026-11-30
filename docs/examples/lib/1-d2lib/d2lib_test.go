package main

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/util-go/assert"
	"github.com/d2lang/util-go/go2"
)

func TestMain_(t *testing.T) {
	main()
}

func TestConfigHash(t *testing.T) {
	diagram1, _, err := d2lib.Compile(context.Background(), "x -> y", &d2lib.CompileOptions{
		LayoutFunc: d2dagrelayout.DefaultLayout,
		ThemeID:    &d2themescatalog.GrapeSoda.ID,
	})
	assert.Success(t, err)
	hash1, err := diagram1.HashID(nil)
	assert.Success(t, err)

	diagram2, _, err := d2lib.Compile(context.Background(), "x -> y", &d2lib.CompileOptions{
		LayoutFunc: d2dagrelayout.DefaultLayout,
		ThemeID:    &d2themescatalog.NeutralGrey.ID,
	})
	assert.Success(t, err)
	hash2, err := diagram2.HashID(nil)
	assert.Success(t, err)

	assert.NotEqual(t, hash1, hash2)
}

func TestHashSalt(t *testing.T) {
	diagram1, _, err := d2lib.Compile(context.Background(), "x -> y", &d2lib.CompileOptions{
		LayoutFunc: d2dagrelayout.DefaultLayout,
		ThemeID:    &d2themescatalog.GrapeSoda.ID,
	})
	assert.Success(t, err)
	hash1, err := diagram1.HashID(nil)
	assert.Success(t, err)

	diagram2, _, err := d2lib.Compile(context.Background(), "x -> y", &d2lib.CompileOptions{
		LayoutFunc: d2dagrelayout.DefaultLayout,
		ThemeID:    &d2themescatalog.GrapeSoda.ID,
	})
	assert.Success(t, err)
	hash2, err := diagram2.HashID(go2.Pointer("asdf"))
	assert.Success(t, err)

	assert.NotEqual(t, hash1, hash2)
}
