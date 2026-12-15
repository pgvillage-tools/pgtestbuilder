package main

import (
	"context"
	"time"
)

// runBackend: run works on the databases with the same functions as the window.
var runBackend = cliBackend{
	selSchema: "pg_temp",
	source: func(ctx context.Context, src ConnSettings) (ServerInfo, Checks, *Catalog, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		conn, err := connect(ctx, src)
		if err != nil {
			return ServerInfo{}, nil, nil, err
		}
		defer conn.Close(context.Background())
		info, checks, err := checkSource(ctx, conn, src)
		if err != nil || checks.HasError() {
			return info, checks, nil, err
		}
		cat, err := ReadCatalogs(ctx, conn, src.SchemaList(), func(string) {})
		return info, checks, cat, err
	},
	target: func(ctx context.Context, tgt, src ConnSettings, srcInfo ServerInfo) (Checks, error) {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		conn, err := connect(ctx, tgt)
		if err != nil {
			return nil, err
		}
		defer conn.Close(context.Background())
		_, _, checks, err := checkTarget(ctx, conn, tgt, src, srcInfo)
		return checks, err
	},
	srcIndexes: func(ctx context.Context, src ConnSettings, cat *Catalog, x *Selector) (*SourceIndexReport, error) {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		conn, err := connect(ctx, src)
		if err != nil {
			return nil, err
		}
		defer conn.Close(context.Background())
		return FindSourceIndexes(ctx, conn, cat, x, nil) // shares estimated from the classes
	},
	build: func(ctx context.Context, src, tgt ConnSettings, version int, owner string, ignored, structOnly []string,
		x *Selector, tr Transformer) (*StructurePlan, *BuildReport, *SelectionResult, error) {
		plan, err := ReadStructurePlan(ctx, src, version, tgt.Schema, owner, ignored, structOnly)
		if err != nil {
			return nil, nil, nil, err
		}
		rep, res, err := BuildWithData(ctx, src, tgt, plan, x, tr, func(string) {})
		return plan, rep, res, err
	},
}
