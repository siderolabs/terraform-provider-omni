// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package omni

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/siderolabs/omni/client/api/omni/specs"
	"github.com/siderolabs/omni/client/pkg/omni/resources/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func accessPolicyResourceSchema(ctx context.Context, t *testing.T) frameworkresource.SchemaResponse {
	t.Helper()

	var resp frameworkresource.SchemaResponse

	(&accessPolicyResource{}).Schema(ctx, frameworkresource.SchemaRequest{}, &resp)
	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

	return resp
}

func TestAccessPolicyNestedAttrTypes(t *testing.T) {
	ctx := t.Context()

	var dataSourceResp datasource.SchemaResponse

	(&accessPolicyDataSource{}).Schema(t.Context(), datasource.SchemaRequest{}, &dataSourceResp)
	require.False(t, dataSourceResp.Diagnostics.HasError(), dataSourceResp.Diagnostics)

	expected := map[string]attr.Type{
		"user_groups":    types.MapType{ElemType: types.ObjectType{AttrTypes: accessPolicyUserGroupAttrTypes}},
		"cluster_groups": types.MapType{ElemType: types.ObjectType{AttrTypes: accessPolicyClusterGroupAttrTypes}},
		"rules":          types.ListType{ElemType: types.ObjectType{AttrTypes: accessPolicyRuleAttrTypes}},
		"tests":          types.ListType{ElemType: types.ObjectType{AttrTypes: accessPolicyTestAttrTypes}},
	}

	resourceSchema := accessPolicyResourceSchema(ctx, t).Schema

	for name, want := range expected {
		assert.Equal(t, want, resourceSchema.Attributes[name].GetType(), "resource "+name)
		assert.Equal(t, want, dataSourceResp.Schema.Attributes[name].GetType(), "data source "+name)
	}
}

func accessPolicyConfig(ctx context.Context, t *testing.T, values map[string]tftypes.Value) tfsdk.Config {
	t.Helper()

	s := accessPolicyResourceSchema(ctx, t).Schema
	objectType := s.Type().TerraformType(ctx).(tftypes.Object) //nolint:errcheck,forcetypeassert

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

func TestAccessPolicyValidateConfig(t *testing.T) {
	ctx := t.Context()
	s := accessPolicyResourceSchema(ctx, t).Schema

	attrType := func(name string) tftypes.Type {
		return s.Type().TerraformType(ctx).(tftypes.Object).AttributeTypes[name] //nolint:errcheck,forcetypeassert
	}

	userGroupsType := attrType("user_groups")
	clusterGroupsType := attrType("cluster_groups")
	rulesType := attrType("rules")
	userGroupType := userGroupsType.(tftypes.Map).ElementType                                                     //nolint:errcheck,forcetypeassert
	clusterGroupType := clusterGroupsType.(tftypes.Map).ElementType                                               //nolint:errcheck,forcetypeassert
	userMatcherType := userGroupType.(tftypes.Object).AttributeTypes["users"].(tftypes.List).ElementType          //nolint:errcheck,forcetypeassert
	clusterMatcherType := clusterGroupType.(tftypes.Object).AttributeTypes["clusters"].(tftypes.List).ElementType //nolint:errcheck,forcetypeassert
	ruleType := rulesType.(tftypes.List).ElementType                                                              //nolint:errcheck,forcetypeassert
	ruleAttrs := ruleType.(tftypes.Object).AttributeTypes                                                         //nolint:errcheck,forcetypeassert
	stringList := tftypes.List{ElementType: tftypes.String}

	unknown := func(typ tftypes.Type) tftypes.Value { return tftypes.NewValue(typ, tftypes.UnknownValue) }
	str := func(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	null := func(typ tftypes.Type) tftypes.Value { return tftypes.NewValue(typ, nil) }
	list := func(typ tftypes.Type, values ...tftypes.Value) tftypes.Value {
		return tftypes.NewValue(tftypes.List{ElementType: typ}, values)
	}
	strs := func(values ...string) tftypes.Value {
		out := make([]tftypes.Value, 0, len(values))
		for _, v := range values {
			out = append(out, str(v))
		}

		return tftypes.NewValue(stringList, out)
	}
	userMatcher := func(match, selectors tftypes.Value) tftypes.Value {
		return tftypes.NewValue(userMatcherType, map[string]tftypes.Value{
			"name": null(tftypes.String), "match": match, "label_selectors": selectors,
		})
	}
	userGroups := func(users tftypes.Value) tftypes.Value {
		return tftypes.NewValue(userGroupsType, map[string]tftypes.Value{
			"admins": tftypes.NewValue(userGroupType, map[string]tftypes.Value{"users": users}),
		})
	}
	clusterMatcher := func(match tftypes.Value) tftypes.Value {
		return tftypes.NewValue(clusterMatcherType, map[string]tftypes.Value{"name": null(tftypes.String), "match": match})
	}
	clusterGroups := func(clusters tftypes.Value) tftypes.Value {
		return tftypes.NewValue(clusterGroupsType, map[string]tftypes.Value{
			"prod": tftypes.NewValue(clusterGroupType, map[string]tftypes.Value{"clusters": clusters}),
		})
	}
	rule := func(users, clusters tftypes.Value) tftypes.Value {
		return tftypes.NewValue(ruleType, map[string]tftypes.Value{
			"users": users, "clusters": clusters, "role": null(tftypes.String), "kubernetes": null(ruleAttrs["kubernetes"]),
		})
	}
	rules := func(values ...tftypes.Value) tftypes.Value { return list(ruleType, values...) }

	for _, tc := range []struct {
		values    map[string]tftypes.Value
		name      string
		wantError string
	}{
		{name: "empty"},
		{name: "unknown user groups", values: map[string]tftypes.Value{
			"user_groups": unknown(userGroupsType),
			"rules":       rules(rule(strs("group/missing"), strs("c"))),
		}},
		{name: "unknown cluster groups", values: map[string]tftypes.Value{
			"cluster_groups": unknown(clusterGroupsType),
			"rules":          rules(rule(strs("u"), strs("group/missing"))),
		}},
		{name: "unknown rules", values: map[string]tftypes.Value{"rules": unknown(rulesType)}},
		{name: "unknown user group", values: map[string]tftypes.Value{
			"user_groups": tftypes.NewValue(userGroupsType, map[string]tftypes.Value{"admins": unknown(userGroupType)}),
		}},
		{name: "unknown users", values: map[string]tftypes.Value{
			"user_groups": userGroups(unknown(tftypes.List{ElementType: userMatcherType})),
		}},
		{name: "unknown user matcher", values: map[string]tftypes.Value{
			"user_groups": userGroups(list(userMatcherType, unknown(userMatcherType))),
		}},
		{name: "unknown match", values: map[string]tftypes.Value{
			"user_groups": userGroups(list(userMatcherType, userMatcher(unknown(tftypes.String), null(stringList)))),
		}},
		{name: "unknown label selectors", values: map[string]tftypes.Value{
			"user_groups": userGroups(list(userMatcherType, userMatcher(null(tftypes.String), unknown(stringList)))),
		}},
		{name: "unknown label selector element", values: map[string]tftypes.Value{
			"user_groups": userGroups(list(userMatcherType, userMatcher(null(tftypes.String),
				tftypes.NewValue(stringList, []tftypes.Value{str("a=b"), unknown(tftypes.String)})))),
		}},
		{name: "unknown clusters", values: map[string]tftypes.Value{
			"cluster_groups": clusterGroups(unknown(tftypes.List{ElementType: clusterMatcherType})),
		}},
		{name: "unknown rule", values: map[string]tftypes.Value{"rules": rules(unknown(ruleType))}},
		{name: "unknown rule users and clusters", values: map[string]tftypes.Value{
			"rules": rules(rule(unknown(stringList), unknown(stringList))),
		}},
		{name: "unknown reference element", values: map[string]tftypes.Value{
			"rules": rules(rule(tftypes.NewValue(stringList, []tftypes.Value{unknown(tftypes.String)}), strs("c"))),
		}},
		{name: "valid", values: map[string]tftypes.Value{
			"user_groups": userGroups(list(userMatcherType,
				userMatcher(str("*@example.com"), null(stringList)),
				userMatcher(null(tftypes.String), strs("role=admin", "team in (a,b)")),
			)),
			"cluster_groups": clusterGroups(list(clusterMatcherType, clusterMatcher(str("prod-*")))),
			"rules":          rules(rule(strs("group/admins", "bob"), strs("group/prod", "c"))),
		}},
		{
			name: "invalid user glob",
			values: map[string]tftypes.Value{
				"user_groups": userGroups(list(userMatcherType, userMatcher(str("[a"), null(stringList)))),
			},
			wantError: "Invalid match pattern",
		},
		{
			name: "invalid cluster glob",
			values: map[string]tftypes.Value{
				"cluster_groups": clusterGroups(list(clusterMatcherType, clusterMatcher(str("[a")))),
			},
			wantError: "Invalid match pattern",
		},
		{
			name: "invalid label selectors",
			values: map[string]tftypes.Value{
				"user_groups": userGroups(list(userMatcherType, userMatcher(null(tftypes.String), strs("a in (")))),
			},
			wantError: "Invalid label selectors",
		},
		{
			name:      "undefined user group with null groups",
			values:    map[string]tftypes.Value{"rules": rules(rule(strs("group/missing"), strs("c")))},
			wantError: "Undefined user group",
		},
		{
			name: "undefined user group with other groups",
			values: map[string]tftypes.Value{
				"user_groups": userGroups(list(userMatcherType, userMatcher(str("*"), null(stringList)))),
				"rules":       rules(rule(strs("group/missing"), strs("c"))),
			},
			wantError: "Undefined user group",
		},
		{
			name:      "undefined cluster group with null groups",
			values:    map[string]tftypes.Value{"rules": rules(rule(strs("u"), strs("group/missing")))},
			wantError: "Undefined cluster group",
		},
		{
			name: "undefined cluster group with other groups",
			values: map[string]tftypes.Value{
				"cluster_groups": clusterGroups(list(clusterMatcherType, clusterMatcher(str("*")))),
				"rules":          rules(rule(strs("u"), strs("group/missing"))),
			},
			wantError: "Undefined cluster group",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var resp frameworkresource.ValidateConfigResponse

			(&accessPolicyResource{}).ValidateConfig(ctx, frameworkresource.ValidateConfigRequest{
				Config: accessPolicyConfig(ctx, t, tc.values),
			}, &resp)

			if tc.wantError == "" {
				assert.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

				return
			}

			require.True(t, resp.Diagnostics.HasError())
			assert.Contains(t, resp.Diagnostics.Errors()[0].Summary(), tc.wantError)
		})
	}
}

func accessPolicyObjectList(t *testing.T, attrTypes map[string]attr.Type, values ...attr.Value) types.List {
	t.Helper()

	var diags diag.Diagnostics

	list := listOf(attrTypes, values, &diags)
	require.False(t, diags.HasError(), diags)

	return list
}

func accessPolicyObject(t *testing.T, attrTypes map[string]attr.Type, values map[string]attr.Value) types.Object {
	t.Helper()

	object, diags := types.ObjectValue(attrTypes, values)
	require.False(t, diags.HasError(), diags)

	return object
}

func accessPolicyStrings(t *testing.T, values ...string) types.List {
	t.Helper()

	var diags diag.Diagnostics

	list := stringList(t.Context(), values, &diags)
	require.False(t, diags.HasError(), diags)

	return list
}

func accessPolicyKubernetes(t *testing.T, groups ...string) types.Object {
	t.Helper()

	impersonate := accessPolicyObject(t, accessPolicyImpersonateAttrTypes, map[string]attr.Value{
		"groups": accessPolicyStrings(t, groups...),
	})

	return accessPolicyObject(t, accessPolicyKubernetesAttrTypes, map[string]attr.Value{"impersonate": impersonate})
}

func accessPolicyRule(t *testing.T, users, clusters []string, role types.String, kubernetes types.Object) attr.Value {
	t.Helper()

	return accessPolicyObject(t, accessPolicyRuleAttrTypes, map[string]attr.Value{
		"users":      accessPolicyStrings(t, users...),
		"clusters":   accessPolicyStrings(t, clusters...),
		"role":       role,
		"kubernetes": kubernetes,
	})
}

func minimalAccessPolicyModel(t *testing.T) accessPolicyModel {
	t.Helper()

	return accessPolicyModel{
		ID:            types.StringValue(auth.AccessPolicyID),
		UserGroups:    types.MapNull(types.ObjectType{AttrTypes: accessPolicyUserGroupAttrTypes}),
		ClusterGroups: types.MapNull(types.ObjectType{AttrTypes: accessPolicyClusterGroupAttrTypes}),
		Rules: accessPolicyObjectList(t, accessPolicyRuleAttrTypes,
			accessPolicyRule(t, []string{"alice@example.com"}, []string{"prod"}, types.StringNull(), types.ObjectNull(accessPolicyKubernetesAttrTypes)),
		),
		Tests: types.ListNull(types.ObjectType{AttrTypes: accessPolicyTestAttrTypes}),
	}
}

func fullAccessPolicyModel(t *testing.T) accessPolicyModel {
	t.Helper()

	var diags diag.Diagnostics

	userMatcher := func(name, match string, selectors ...string) attr.Value {
		selectorList := types.ListNull(types.StringType)
		if len(selectors) > 0 {
			selectorList = accessPolicyStrings(t, selectors...)
		}

		return accessPolicyObject(t, accessPolicyUserMatcherAttrTypes, map[string]attr.Value{
			"name": optionalString(name), "match": optionalString(match), "label_selectors": selectorList,
		})
	}
	clusterMatcher := func(name, match string) attr.Value {
		return accessPolicyObject(t, accessPolicyClusterMatcherAttrTypes, map[string]attr.Value{
			"name": optionalString(name), "match": optionalString(match),
		})
	}

	userGroups, d := types.MapValue(types.ObjectType{AttrTypes: accessPolicyUserGroupAttrTypes}, map[string]attr.Value{
		"admins": accessPolicyObject(t, accessPolicyUserGroupAttrTypes, map[string]attr.Value{
			"users": accessPolicyObjectList(t, accessPolicyUserMatcherAttrTypes,
				userMatcher("alice@example.com", ""),
				userMatcher("", "*@example.com"),
				userMatcher("", "", "team=ops", "env in (a,b)"),
			),
		}),
	})
	diags.Append(d...)

	clusterGroups, d := types.MapValue(types.ObjectType{AttrTypes: accessPolicyClusterGroupAttrTypes}, map[string]attr.Value{
		"prod": accessPolicyObject(t, accessPolicyClusterGroupAttrTypes, map[string]attr.Value{
			"clusters": accessPolicyObjectList(t, accessPolicyClusterMatcherAttrTypes,
				clusterMatcher("prod-1", ""), clusterMatcher("", "staging-*")),
		}),
	})
	diags.Append(d...)

	labels, d := types.MapValueFrom(t.Context(), types.StringType, map[string]string{"team": "ops", "empty": ""})
	diags.Append(d...)

	test := accessPolicyObject(t, accessPolicyTestAttrTypes, map[string]attr.Value{
		"name": types.StringValue("admin can access prod"),
		"user": accessPolicyObject(t, accessPolicyTestUserAttrTypes, map[string]attr.Value{
			"name": types.StringValue("bob@example.com"), "labels": labels,
		}),
		"cluster": accessPolicyObject(t, accessPolicyTestClusterAttrTypes, map[string]attr.Value{
			"name": types.StringValue("prod-1"),
		}),
		"expected": accessPolicyObject(t, accessPolicyTestExpectedAttrTypes, map[string]attr.Value{
			"role": types.StringValue("Admin"), "kubernetes": accessPolicyKubernetes(t),
		}),
	})

	require.False(t, diags.HasError(), diags)

	return accessPolicyModel{
		ID:            types.StringValue(auth.AccessPolicyID),
		UserGroups:    userGroups,
		ClusterGroups: clusterGroups,
		Rules: accessPolicyObjectList(t, accessPolicyRuleAttrTypes,
			accessPolicyRule(t, []string{"group/admins"}, []string{"group/prod"}, types.StringValue("Admin"), accessPolicyKubernetes(t, "system:masters")),
			accessPolicyRule(t, []string{"carol@example.com"}, []string{"dev"}, types.StringNull(), types.ObjectNull(accessPolicyKubernetesAttrTypes)),
		),
		Tests: accessPolicyObjectList(t, accessPolicyTestAttrTypes, test),
	}
}

func roundTripAccessPolicy(t *testing.T, policy *auth.AccessPolicy, plan accessPolicyModel) accessPolicyModel {
	t.Helper()

	var diags diag.Diagnostics

	applyAccessPolicyModel(t.Context(), plan, policy, &diags)
	require.False(t, diags.HasError(), diags)

	var got accessPolicyModel

	accessPolicyToModel(t.Context(), policy, &got, &diags)
	require.False(t, diags.HasError(), diags)

	return got
}

func TestAccessPolicyRoundTrip(t *testing.T) {
	t.Run("minimal", func(t *testing.T) {
		plan := minimalAccessPolicyModel(t)
		policy := auth.NewAccessPolicy()

		assert.Equal(t, plan, roundTripAccessPolicy(t, policy, plan))

		spec := policy.TypedSpec().Value

		assert.Nil(t, spec.UserGroups)
		assert.Nil(t, spec.Tests)
		assert.Nil(t, spec.Rules[0].Kubernetes)
	})

	t.Run("full", func(t *testing.T) {
		plan := fullAccessPolicyModel(t)
		policy := auth.NewAccessPolicy()

		assert.Equal(t, plan, roundTripAccessPolicy(t, policy, plan))

		spec := policy.TypedSpec().Value

		assert.Equal(t, "*@example.com", spec.UserGroups["admins"].Users[1].Match)
		assert.Equal(t, []string{"system:masters"}, spec.Rules[0].Kubernetes.Impersonate.Groups)
		assert.NotNil(t, spec.Tests[0].Expected.Kubernetes.Impersonate)
		assert.Empty(t, spec.Tests[0].Expected.Kubernetes.Impersonate.Groups)
	})

	t.Run("clears removed sections", func(t *testing.T) {
		policy := auth.NewAccessPolicy()

		roundTripAccessPolicy(t, policy, fullAccessPolicyModel(t))

		plan := minimalAccessPolicyModel(t)
		got := roundTripAccessPolicy(t, policy, plan)

		assert.Equal(t, plan, got)

		spec := policy.TypedSpec().Value

		assert.Empty(t, spec.UserGroups)
		assert.Empty(t, spec.ClusterGroups)
		assert.Empty(t, spec.Tests)
		assert.Len(t, spec.Rules, 1)
		assert.IsType(t, &specs.AccessPolicyRule{}, spec.Rules[0])
	})
}

func TestAccessPolicyUserMatcherExactlyOne(t *testing.T) {
	ctx := t.Context()
	s := accessPolicyResourceSchema(ctx, t).Schema

	userGroupsType := s.Type().TerraformType(ctx).(tftypes.Object).AttributeTypes["user_groups"]         //nolint:errcheck,forcetypeassert
	userGroupType := userGroupsType.(tftypes.Map).ElementType                                            //nolint:errcheck,forcetypeassert
	userMatcherType := userGroupType.(tftypes.Object).AttributeTypes["users"].(tftypes.List).ElementType //nolint:errcheck,forcetypeassert
	selectorsType := tftypes.List{ElementType: tftypes.String}

	users, ok := s.Attributes["user_groups"].(schema.MapNestedAttribute).NestedObject.Attributes["users"].(schema.ListNestedAttribute)
	require.True(t, ok)

	nameAttribute, ok := users.NestedObject.Attributes["name"].(schema.StringAttribute)
	require.True(t, ok)

	name := tftypes.NewValue(tftypes.String, "alice")
	match := tftypes.NewValue(tftypes.String, "*")
	selectors := tftypes.NewValue(selectorsType, []tftypes.Value{tftypes.NewValue(tftypes.String, "a=b")})

	for _, tc := range []struct {
		name    string
		set     [3]bool
		wantErr bool
	}{
		{name: "none", wantErr: true},
		{name: "name", set: [3]bool{true, false, false}},
		{name: "match", set: [3]bool{false, true, false}},
		{name: "label selectors", set: [3]bool{false, false, true}},
		{name: "name and match", set: [3]bool{true, true, false}, wantErr: true},
		{name: "match and label selectors", set: [3]bool{false, true, true}, wantErr: true},
		{name: "all", set: [3]bool{true, true, true}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := [3]tftypes.Value{
				tftypes.NewValue(tftypes.String, nil), tftypes.NewValue(tftypes.String, nil), tftypes.NewValue(selectorsType, nil),
			}
			if tc.set[0] {
				values[0] = name
			}

			if tc.set[1] {
				values[1] = match
			}

			if tc.set[2] {
				values[2] = selectors
			}

			matcher := tftypes.NewValue(userMatcherType, map[string]tftypes.Value{
				"name": values[0], "match": values[1], "label_selectors": values[2],
			})
			group := tftypes.NewValue(userGroupType, map[string]tftypes.Value{
				"users": tftypes.NewValue(tftypes.List{ElementType: userMatcherType}, []tftypes.Value{matcher}),
			})
			config := accessPolicyConfig(ctx, t, map[string]tftypes.Value{
				"user_groups": tftypes.NewValue(userGroupsType, map[string]tftypes.Value{"g": group}),
			})

			at := path.Root("user_groups").AtMapKey("g").AtName("users").AtListIndex(0).AtName("name")

			var nameValue types.String

			require.False(t, config.GetAttribute(ctx, at, &nameValue).HasError())

			var diags diag.Diagnostics

			for _, v := range nameAttribute.Validators {
				resp := &validator.StringResponse{}

				v.ValidateString(ctx, validator.StringRequest{
					Path: at, PathExpression: at.Expression(), Config: config, ConfigValue: nameValue,
				}, resp)

				diags.Append(resp.Diagnostics...)
			}

			assert.Equal(t, tc.wantErr, diags.HasError(), diags)
		})
	}
}
