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
	target: func(ctx context.Context, tgt, src ConnSettings, srcInfo ServerInfo, reg *TargetRegistry) (ServerInfo, TargetState, Checks, error) {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		conn, err := connect(ctx, tgt)
		if err != nil {
			return ServerInfo{}, TargetState{}, nil, err
		}
		defer conn.Close(context.Background())
		return checkTarget(ctx, conn, tgt, src, srcInfo, reg)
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
		x *Selector, tr Transformer, guard *BuildGuard) (*StructurePlan, *BuildReport, *SelectionResult, error) {
		plan, err := ReadStructurePlan(ctx, src, version, tgt.Schema, owner, ignored, structOnly)
		if err != nil {
			return nil, nil, nil, err
		}
		rep, res, err := BuildWithData(ctx, src, tgt, plan, x, tr, guard, func(string) {})
		return plan, rep, res, err
	},
}
