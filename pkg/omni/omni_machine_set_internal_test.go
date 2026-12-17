// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package omni

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/siderolabs/omni/client/pkg/omni/resources/omni"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func machineSetSchema(t *testing.T) frameworkresource.SchemaResponse {
	t.Helper()

	var resp frameworkresource.SchemaResponse

	(&machineSetResource{}).Schema(t.Context(), frameworkresource.SchemaRequest{}, &resp)
	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

	return resp
}

// TestMachineSetNestedAttrTypes keeps the attribute types the model encodes nested objects with in
// step with the schema: a mismatch would only surface as a conversion error at apply time.
func TestMachineSetNestedAttrTypes(t *testing.T) {
	s := machineSetSchema(t).Schema

	for name, attrTypes := range map[string]map[string]attr.Type{
		"update_strategy":  machineSetStrategyAttrTypes,
		"delete_strategy":  machineSetStrategyAttrTypes,
		"upgrade_strategy": machineSetStrategyAttrTypes,
		"machine_class":    machineSetMachineClassAttrTypes,
		"bootstrap_spec":   machineSetBootstrapSpecAttrTypes,
	} {
		assert.Equal(t, types.ObjectType{AttrTypes: attrTypes}, s.Attributes[name].GetType(), name)
	}
}

// machineSetConfig builds a configuration for the machine set schema: every attribute is null
// unless set in values.
func machineSetConfig(t *testing.T, values map[string]tftypes.Value) tfsdk.Config {
	t.Helper()

	s := machineSetSchema(t).Schema
	objectType := s.Type().TerraformType(t.Context()).(tftypes.Object) //nolint:errcheck,forcetypeassert

	attrs := make(map[string]tftypes.Value, len(objectType.AttributeTypes))
	for name, attrType := range objectType.AttributeTypes {
		attrs[name] = tftypes.NewValue(attrType, nil)
	}

	for name, value := range values {
		require.Contains(t, attrs, name)

		attrs[name] = value
	}

	return tfsdk.Config{Schema: s, Raw: tftypes.NewValue(objectType, attrs)}
}

func TestMachineSetValidateConfig(t *testing.T) {
	strategyType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"type": tftypes.String, "max_parallelism": tftypes.Number}}
	machineClassType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{
		"name": tftypes.String, "size": tftypes.Number, "allocation_type": tftypes.String,
	}}
	bootstrapSpecType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"cluster_uuid": tftypes.String, "snapshot": tftypes.String}}

	unknown := func(typ tftypes.Type) tftypes.Value { return tftypes.NewValue(typ, tftypes.UnknownValue) }
	str := func(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	machineClass := func(allocationType, size tftypes.Value) tftypes.Value {
		return tftypes.NewValue(machineClassType, map[string]tftypes.Value{
			"name": str("pool"), "size": size, "allocation_type": allocationType,
		})
	}

	nullNumber := tftypes.NewValue(tftypes.Number, nil)
	nullString := tftypes.NewValue(tftypes.String, nil)

	for _, tc := range []struct {
		values    map[string]tftypes.Value
		name      string
		wantError string
	}{
		{
			// https://github.com/siderolabs/terraform-provider-omni/issues/29: every nested object
			// may come from a value that is not known yet, such as a variable during validation.
			name: "unknown nested objects",
			values: map[string]tftypes.Value{
				"cluster":          str("c"),
				"role":             str(machineSetRoleControlPlane),
				"machine_class":    unknown(machineClassType),
				"bootstrap_spec":   unknown(bootstrapSpecType),
				"update_strategy":  unknown(strategyType),
				"delete_strategy":  unknown(strategyType),
				"upgrade_strategy": unknown(strategyType),
			},
		},
		{
			name: "unknown bootstrap spec on workers",
			values: map[string]tftypes.Value{
				"cluster":        str("c"),
				"role":           str(machineSetRoleWorker),
				"bootstrap_spec": unknown(bootstrapSpecType),
			},
		},
		{
			name: "unknown allocation type without size",
			values: map[string]tftypes.Value{
				"cluster":       str("c"),
				"role":          str(machineSetRoleWorker),
				"machine_class": machineClass(unknown(tftypes.String), nullNumber),
			},
		},
		{
			name: "unknown size",
			values: map[string]tftypes.Value{
				"cluster":       str("c"),
				"role":          str(machineSetRoleWorker),
				"machine_class": machineClass(nullString, unknown(tftypes.Number)),
			},
		},
		{
			name: "unlimited allocation without size",
			values: map[string]tftypes.Value{
				"cluster":       str("c"),
				"role":          str(machineSetRoleWorker),
				"machine_class": machineClass(str("Unlimited"), nullNumber),
			},
		},
		{
			name: "static allocation without size",
			values: map[string]tftypes.Value{
				"cluster":       str("c"),
				"role":          str(machineSetRoleWorker),
				"machine_class": machineClass(nullString, nullNumber),
			},
			wantError: "'machine_class.size' field is required",
		},
		{
			name: "bootstrap spec on workers",
			values: map[string]tftypes.Value{
				"cluster": str("c"),
				"role":    str(machineSetRoleWorker),
				"bootstrap_spec": tftypes.NewValue(bootstrapSpecType, map[string]tftypes.Value{
					"cluster_uuid": str("uuid"), "snapshot": str("snap"),
				}),
			},
			wantError: "'bootstrap_spec' block is only valid",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var resp frameworkresource.ValidateConfigResponse

			(&machineSetResource{}).ValidateConfig(t.Context(), frameworkresource.ValidateConfigRequest{
				Config: machineSetConfig(t, tc.values),
			}, &resp)

			if tc.wantError == "" {
				assert.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

				return
			}

			require.True(t, resp.Diagnostics.HasError())
			assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), tc.wantError)
		})
	}
}

// TestMachineSetSpecRoundTrip checks that a model written to a MachineSet reads back unchanged.
func TestMachineSetSpecRoundTrip(t *testing.T) {
	ctx := t.Context()
	r := &machineSetResource{}

	object := func(attrTypes map[string]attr.Type, values map[string]attr.Value) types.Object {
		value, diags := types.ObjectValue(attrTypes, values)
		require.False(t, diags.HasError(), diags)

		return value
	}

	strategy := object(machineSetStrategyAttrTypes, map[string]attr.Value{
		"type": types.StringValue("Rolling"), "max_parallelism": types.Int64Value(2),
	})

	for _, tc := range []struct {
		model machineSetResourceModel
		name  string
	}{
		{
			name: "control plane with machine class and bootstrap spec",
			model: machineSetResourceModel{
				ID:              types.StringValue("c-control-planes"),
				Name:            types.StringValue("control-planes"),
				Cluster:         types.StringValue("c"),
				Role:            types.StringValue(machineSetRoleControlPlane),
				UpdateStrategy:  strategy,
				DeleteStrategy:  types.ObjectNull(machineSetStrategyAttrTypes),
				UpgradeStrategy: types.ObjectNull(machineSetStrategyAttrTypes),
				MachineClass: object(machineSetMachineClassAttrTypes, map[string]attr.Value{
					"name": types.StringValue("pool"), "size": types.Int64Value(3), "allocation_type": types.StringValue(machineSetAllocationStatic),
				}),
				BootstrapSpec: object(machineSetBootstrapSpecAttrTypes, map[string]attr.Value{
					"cluster_uuid": types.StringValue("uuid"), "snapshot": types.StringValue("snap"),
				}),
			},
		},
		{
			name: "workers without nested objects",
			model: machineSetResourceModel{
				ID:              types.StringValue("c-workers"),
				Name:            types.StringValue("workers"),
				Cluster:         types.StringValue("c"),
				Role:            types.StringValue(machineSetRoleWorker),
				UpdateStrategy:  types.ObjectNull(machineSetStrategyAttrTypes),
				DeleteStrategy:  types.ObjectNull(machineSetStrategyAttrTypes),
				UpgradeStrategy: types.ObjectNull(machineSetStrategyAttrTypes),
				MachineClass:    types.ObjectNull(machineSetMachineClassAttrTypes),
				BootstrapSpec:   types.ObjectNull(machineSetBootstrapSpecAttrTypes),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var diags diag.Diagnostics

			nested := tc.model.nested(ctx, &diags)
			require.False(t, diags.HasError(), diags)

			machineSet := omni.NewMachineSet(machineSetID(tc.model))
			setMachineSetLabels(machineSet, tc.model.Cluster.ValueString(), tc.model.Role.ValueString())
			require.NoError(t, r.applyMachineSetModel(tc.model, nested, machineSet))

			got := tc.model
			r.machineSetToModel(ctx, machineSet, &got, &diags)
			require.False(t, diags.HasError(), diags)

			assert.Equal(t, tc.model, got)
		})
	}
}

// TestMachineSetApplyRequiresStaticSize covers values that were unknown during ValidateConfig and
// resolve at apply time: a Static allocation without a size must not reach Omni as zero machines.
func TestMachineSetApplyRequiresStaticSize(t *testing.T) {
	ctx := t.Context()
	r := &machineSetResource{}

	for _, tc := range []struct {
		name           string
		allocationType types.String
		size           types.Int64
		wantErr        bool
	}{
		{name: "default without size", allocationType: types.StringNull(), size: types.Int64Null(), wantErr: true},
		{name: "empty without size", allocationType: types.StringValue(""), size: types.Int64Null(), wantErr: true},
		{name: "static without size", allocationType: types.StringValue(machineSetAllocationStatic), size: types.Int64Null(), wantErr: true},
		{name: "static with size", allocationType: types.StringValue(machineSetAllocationStatic), size: types.Int64Value(1)},
		{name: "unlimited without size", allocationType: types.StringValue("Unlimited"), size: types.Int64Null()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			machineClass, diags := types.ObjectValue(machineSetMachineClassAttrTypes, map[string]attr.Value{
				"name": types.StringValue("pool"), "size": tc.size, "allocation_type": tc.allocationType,
			})
			require.False(t, diags.HasError(), diags)

			model := machineSetResourceModel{
				ID:              types.StringValue("c-workers"),
				Cluster:         types.StringValue("c"),
				Role:            types.StringValue(machineSetRoleWorker),
				UpdateStrategy:  types.ObjectNull(machineSetStrategyAttrTypes),
				DeleteStrategy:  types.ObjectNull(machineSetStrategyAttrTypes),
				UpgradeStrategy: types.ObjectNull(machineSetStrategyAttrTypes),
				MachineClass:    machineClass,
				BootstrapSpec:   types.ObjectNull(machineSetBootstrapSpecAttrTypes),
			}

			nested := model.nested(ctx, &diags)
			require.False(t, diags.HasError(), diags)

			err := r.applyMachineSetModel(model, nested, omni.NewMachineSet(machineSetID(model)))
			if tc.wantErr {
				require.ErrorContains(t, err, "machine_class.size is required")
			} else {
				require.NoError(t, err)
			}
		})
	}
}
