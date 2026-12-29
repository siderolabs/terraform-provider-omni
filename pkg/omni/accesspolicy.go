// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package omni

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/siderolabs/omni/client/api/omni/specs"
	"github.com/siderolabs/omni/client/pkg/access/role"
	"github.com/siderolabs/omni/client/pkg/cosi/labels"
	"github.com/siderolabs/omni/client/pkg/omni/resources/auth"
)

const accessPolicyGroupPrefix = "group/"

// accessPolicyRoleNames are the roles an access policy can assign; Auditor and InfraProvider are not assignable.
var accessPolicyRoleNames = []string{string(role.None), string(role.Reader), string(role.Operator), string(role.Admin)}

// accessPolicyModel maps the omni_access_policy resource and data source schemas.
type accessPolicyModel struct {
	ID            types.String `tfsdk:"id"`
	UserGroups    types.Map    `tfsdk:"user_groups"`
	ClusterGroups types.Map    `tfsdk:"cluster_groups"`
	Rules         types.List   `tfsdk:"rules"`
	Tests         types.List   `tfsdk:"tests"`
}

type accessPolicyUserGroupModel struct {
	Users types.List `tfsdk:"users"`
}

type accessPolicyUserMatcherModel struct {
	Name           types.String `tfsdk:"name"`
	Match          types.String `tfsdk:"match"`
	LabelSelectors types.List   `tfsdk:"label_selectors"`
}

type accessPolicyClusterGroupModel struct {
	Clusters types.List `tfsdk:"clusters"`
}

type accessPolicyClusterMatcherModel struct {
	Name  types.String `tfsdk:"name"`
	Match types.String `tfsdk:"match"`
}

type accessPolicyRuleModel struct {
	Users      types.List   `tfsdk:"users"`
	Clusters   types.List   `tfsdk:"clusters"`
	Role       types.String `tfsdk:"role"`
	Kubernetes types.Object `tfsdk:"kubernetes"`
}

type accessPolicyKubernetesModel struct {
	Impersonate types.Object `tfsdk:"impersonate"`
}

type accessPolicyImpersonateModel struct {
	Groups types.List `tfsdk:"groups"`
}

type accessPolicyTestModel struct {
	Name     types.String `tfsdk:"name"`
	User     types.Object `tfsdk:"user"`
	Cluster  types.Object `tfsdk:"cluster"`
	Expected types.Object `tfsdk:"expected"`
}

type accessPolicyTestUserModel struct {
	Name   types.String `tfsdk:"name"`
	Labels types.Map    `tfsdk:"labels"`
}

type accessPolicyTestClusterModel struct {
	Name types.String `tfsdk:"name"`
}

type accessPolicyTestExpectedModel struct {
	Role       types.String `tfsdk:"role"`
	Kubernetes types.Object `tfsdk:"kubernetes"`
}

var (
	accessPolicyUserMatcherAttrTypes = map[string]attr.Type{
		"name":            types.StringType,
		"match":           types.StringType,
		"label_selectors": types.ListType{ElemType: types.StringType},
	}
	accessPolicyUserGroupAttrTypes = map[string]attr.Type{
		"users": types.ListType{ElemType: types.ObjectType{AttrTypes: accessPolicyUserMatcherAttrTypes}},
	}
	accessPolicyClusterMatcherAttrTypes = map[string]attr.Type{
		"name":  types.StringType,
		"match": types.StringType,
	}
	accessPolicyClusterGroupAttrTypes = map[string]attr.Type{
		"clusters": types.ListType{ElemType: types.ObjectType{AttrTypes: accessPolicyClusterMatcherAttrTypes}},
	}
	accessPolicyImpersonateAttrTypes = map[string]attr.Type{
		"groups": types.ListType{ElemType: types.StringType},
	}
	accessPolicyKubernetesAttrTypes = map[string]attr.Type{
		"impersonate": types.ObjectType{AttrTypes: accessPolicyImpersonateAttrTypes},
	}
	accessPolicyRuleAttrTypes = map[string]attr.Type{
		"users":      types.ListType{ElemType: types.StringType},
		"clusters":   types.ListType{ElemType: types.StringType},
		"role":       types.StringType,
		"kubernetes": types.ObjectType{AttrTypes: accessPolicyKubernetesAttrTypes},
	}
	accessPolicyTestUserAttrTypes = map[string]attr.Type{
		"name":   types.StringType,
		"labels": types.MapType{ElemType: types.StringType},
	}
	accessPolicyTestClusterAttrTypes = map[string]attr.Type{
		"name": types.StringType,
	}
	accessPolicyTestExpectedAttrTypes = map[string]attr.Type{
		"role":       types.StringType,
		"kubernetes": types.ObjectType{AttrTypes: accessPolicyKubernetesAttrTypes},
	}
	accessPolicyTestAttrTypes = map[string]attr.Type{
		"name":     types.StringType,
		"user":     types.ObjectType{AttrTypes: accessPolicyTestUserAttrTypes},
		"cluster":  types.ObjectType{AttrTypes: accessPolicyTestClusterAttrTypes},
		"expected": types.ObjectType{AttrTypes: accessPolicyTestExpectedAttrTypes},
	}
)

// decodeObject decodes an object element into its model; nil when it is null, unknown or not an object.
func decodeObject[T any](ctx context.Context, value attr.Value, diags *diag.Diagnostics) *T {
	object, ok := value.(types.Object)
	if !ok {
		return nil
	}

	return objectAs[T](ctx, object, diags)
}

// stringElements returns the string elements of a list; nil when the list is null or unknown.
func stringElements(ctx context.Context, list types.List, diags *diag.Diagnostics) []string {
	if list.IsNull() || list.IsUnknown() {
		return nil
	}

	var out []string

	diags.Append(list.ElementsAs(ctx, &out, false)...)

	return out
}

// stringMapElements returns the entries of a string map; nil when it is null or unknown.
func stringMapElements(ctx context.Context, m types.Map, diags *diag.Diagnostics) map[string]string {
	if m.IsNull() || m.IsUnknown() {
		return nil
	}

	var out map[string]string

	diags.Append(m.ElementsAs(ctx, &out, false)...)

	return out
}

// applyAccessPolicyModel overwrites the access policy spec with the model.
func applyAccessPolicyModel(ctx context.Context, plan accessPolicyModel, policy *auth.AccessPolicy, diags *diag.Diagnostics) {
	spec := policy.TypedSpec().Value

	spec.UserGroups = nil
	spec.ClusterGroups = nil
	spec.Rules = nil
	spec.Tests = nil

	if !plan.UserGroups.IsNull() && !plan.UserGroups.IsUnknown() {
		spec.UserGroups = make(map[string]*specs.AccessPolicyUserGroup, len(plan.UserGroups.Elements()))

		for name, element := range plan.UserGroups.Elements() {
			if group := decodeObject[accessPolicyUserGroupModel](ctx, element, diags); group != nil {
				spec.UserGroups[name] = userGroupToSpec(ctx, group, diags)
			}
		}
	}

	if !plan.ClusterGroups.IsNull() && !plan.ClusterGroups.IsUnknown() {
		spec.ClusterGroups = make(map[string]*specs.AccessPolicyClusterGroup, len(plan.ClusterGroups.Elements()))

		for name, element := range plan.ClusterGroups.Elements() {
			if group := decodeObject[accessPolicyClusterGroupModel](ctx, element, diags); group != nil {
				spec.ClusterGroups[name] = clusterGroupToSpec(ctx, group, diags)
			}
		}
	}

	if !plan.Rules.IsNull() && !plan.Rules.IsUnknown() {
		for _, element := range plan.Rules.Elements() {
			if rule := decodeObject[accessPolicyRuleModel](ctx, element, diags); rule != nil {
				spec.Rules = append(spec.Rules, ruleToSpec(ctx, rule, diags))
			}
		}
	}

	if !plan.Tests.IsNull() && !plan.Tests.IsUnknown() {
		for _, element := range plan.Tests.Elements() {
			if test := decodeObject[accessPolicyTestModel](ctx, element, diags); test != nil {
				spec.Tests = append(spec.Tests, testToSpec(ctx, test, diags))
			}
		}
	}
}

func userGroupToSpec(ctx context.Context, group *accessPolicyUserGroupModel, diags *diag.Diagnostics) *specs.AccessPolicyUserGroup {
	out := &specs.AccessPolicyUserGroup{}

	for _, element := range group.Users.Elements() {
		if user := decodeObject[accessPolicyUserMatcherModel](ctx, element, diags); user != nil {
			out.Users = append(out.Users, &specs.AccessPolicyUserGroup_User{
				Name:           user.Name.ValueString(),
				Match:          user.Match.ValueString(),
				LabelSelectors: stringElements(ctx, user.LabelSelectors, diags),
			})
		}
	}

	return out
}

func clusterGroupToSpec(ctx context.Context, group *accessPolicyClusterGroupModel, diags *diag.Diagnostics) *specs.AccessPolicyClusterGroup {
	out := &specs.AccessPolicyClusterGroup{}

	for _, element := range group.Clusters.Elements() {
		if cluster := decodeObject[accessPolicyClusterMatcherModel](ctx, element, diags); cluster != nil {
			out.Clusters = append(out.Clusters, &specs.AccessPolicyClusterGroup_Cluster{
				Name:  cluster.Name.ValueString(),
				Match: cluster.Match.ValueString(),
			})
		}
	}

	return out
}

// impersonateGroups returns the impersonated groups of a kubernetes object and whether impersonation is set.
func impersonateGroups(ctx context.Context, kubernetes types.Object, diags *diag.Diagnostics) ([]string, bool) {
	k8s := objectAs[accessPolicyKubernetesModel](ctx, kubernetes, diags)
	if k8s == nil {
		return nil, false
	}

	impersonate := objectAs[accessPolicyImpersonateModel](ctx, k8s.Impersonate, diags)
	if impersonate == nil {
		return nil, false
	}

	return stringElements(ctx, impersonate.Groups, diags), true
}

func ruleToSpec(ctx context.Context, rule *accessPolicyRuleModel, diags *diag.Diagnostics) *specs.AccessPolicyRule {
	out := &specs.AccessPolicyRule{
		Users:    stringElements(ctx, rule.Users, diags),
		Clusters: stringElements(ctx, rule.Clusters, diags),
		Role:     rule.Role.ValueString(),
	}

	if groups, ok := impersonateGroups(ctx, rule.Kubernetes, diags); ok {
		out.Kubernetes = &specs.AccessPolicyRule_Kubernetes{
			Impersonate: &specs.AccessPolicyRule_Kubernetes_Impersonate{Groups: groups},
		}
	}

	return out
}

func testToSpec(ctx context.Context, test *accessPolicyTestModel, diags *diag.Diagnostics) *specs.AccessPolicyTest {
	out := &specs.AccessPolicyTest{Name: test.Name.ValueString()}

	if user := objectAs[accessPolicyTestUserModel](ctx, test.User, diags); user != nil {
		out.User = &specs.AccessPolicyTest_User{
			Name:   user.Name.ValueString(),
			Labels: stringMapElements(ctx, user.Labels, diags),
		}
	}

	if cluster := objectAs[accessPolicyTestClusterModel](ctx, test.Cluster, diags); cluster != nil {
		out.Cluster = &specs.AccessPolicyTest_Cluster{Name: cluster.Name.ValueString()}
	}

	if expected := objectAs[accessPolicyTestExpectedModel](ctx, test.Expected, diags); expected != nil {
		out.Expected = &specs.AccessPolicyTest_Expected{Role: expected.Role.ValueString()}

		if groups, ok := impersonateGroups(ctx, expected.Kubernetes, diags); ok {
			out.Expected.Kubernetes = &specs.AccessPolicyTest_Expected_Kubernetes{
				Impersonate: &specs.AccessPolicyTest_Expected_Kubernetes_Impersonate{Groups: groups},
			}
		}
	}

	return out
}

// accessPolicyToModel populates the model from an access policy read from Omni.
func accessPolicyToModel(ctx context.Context, policy *auth.AccessPolicy, model *accessPolicyModel, diags *diag.Diagnostics) {
	spec := policy.TypedSpec().Value

	model.ID = types.StringValue(policy.Metadata().ID())

	model.UserGroups = types.MapNull(types.ObjectType{AttrTypes: accessPolicyUserGroupAttrTypes})

	if len(spec.GetUserGroups()) > 0 {
		elements := make(map[string]attr.Value, len(spec.GetUserGroups()))

		for name, group := range spec.GetUserGroups() {
			users := make([]attr.Value, 0, len(group.GetUsers()))

			for _, user := range group.GetUsers() {
				users = append(users, objectFrom(ctx, accessPolicyUserMatcherAttrTypes, &accessPolicyUserMatcherModel{
					Name:           optionalString(user.GetName()),
					Match:          optionalString(user.GetMatch()),
					LabelSelectors: optionalList(ctx, user.GetLabelSelectors(), diags),
				}, diags))
			}

			elements[name] = objectFrom(ctx, accessPolicyUserGroupAttrTypes, &accessPolicyUserGroupModel{
				Users: listOf(accessPolicyUserMatcherAttrTypes, users, diags),
			}, diags)
		}

		var d diag.Diagnostics

		model.UserGroups, d = types.MapValue(types.ObjectType{AttrTypes: accessPolicyUserGroupAttrTypes}, elements)
		diags.Append(d...)
	}

	model.ClusterGroups = types.MapNull(types.ObjectType{AttrTypes: accessPolicyClusterGroupAttrTypes})

	if len(spec.GetClusterGroups()) > 0 {
		elements := make(map[string]attr.Value, len(spec.GetClusterGroups()))

		for name, group := range spec.GetClusterGroups() {
			clusters := make([]attr.Value, 0, len(group.GetClusters()))

			for _, cluster := range group.GetClusters() {
				clusters = append(clusters, objectFrom(ctx, accessPolicyClusterMatcherAttrTypes, &accessPolicyClusterMatcherModel{
					Name:  optionalString(cluster.GetName()),
					Match: optionalString(cluster.GetMatch()),
				}, diags))
			}

			elements[name] = objectFrom(ctx, accessPolicyClusterGroupAttrTypes, &accessPolicyClusterGroupModel{
				Clusters: listOf(accessPolicyClusterMatcherAttrTypes, clusters, diags),
			}, diags)
		}

		var d diag.Diagnostics

		model.ClusterGroups, d = types.MapValue(types.ObjectType{AttrTypes: accessPolicyClusterGroupAttrTypes}, elements)
		diags.Append(d...)
	}

	model.Rules = types.ListNull(types.ObjectType{AttrTypes: accessPolicyRuleAttrTypes})

	if len(spec.GetRules()) > 0 {
		rules := make([]attr.Value, 0, len(spec.GetRules()))

		for _, rule := range spec.GetRules() {
			var groups *[]string

			if impersonate := rule.GetKubernetes().GetImpersonate(); impersonate != nil {
				groups = &impersonate.Groups
			}

			rules = append(rules, objectFrom(ctx, accessPolicyRuleAttrTypes, &accessPolicyRuleModel{
				Users:      stringList(ctx, rule.GetUsers(), diags),
				Clusters:   stringList(ctx, rule.GetClusters(), diags),
				Role:       optionalString(rule.GetRole()),
				Kubernetes: kubernetesToObject(ctx, groups, diags),
			}, diags))
		}

		model.Rules = listOf(accessPolicyRuleAttrTypes, rules, diags)
	}

	model.Tests = types.ListNull(types.ObjectType{AttrTypes: accessPolicyTestAttrTypes})

	if len(spec.GetTests()) > 0 {
		tests := make([]attr.Value, 0, len(spec.GetTests()))

		for _, test := range spec.GetTests() {
			tests = append(tests, testToObject(ctx, test, diags))
		}

		model.Tests = listOf(accessPolicyTestAttrTypes, tests, diags)
	}
}

func testToObject(ctx context.Context, test *specs.AccessPolicyTest, diags *diag.Diagnostics) attr.Value {
	var groups *[]string

	if impersonate := test.GetExpected().GetKubernetes().GetImpersonate(); impersonate != nil {
		groups = &impersonate.Groups
	}

	return objectFrom(ctx, accessPolicyTestAttrTypes, &accessPolicyTestModel{
		Name: types.StringValue(test.GetName()),
		User: objectFrom(ctx, accessPolicyTestUserAttrTypes, &accessPolicyTestUserModel{
			Name:   types.StringValue(test.GetUser().GetName()),
			Labels: optionalMap(ctx, test.GetUser().GetLabels(), diags),
		}, diags),
		Cluster: objectFrom(ctx, accessPolicyTestClusterAttrTypes, &accessPolicyTestClusterModel{
			Name: types.StringValue(test.GetCluster().GetName()),
		}, diags),
		Expected: objectFrom(ctx, accessPolicyTestExpectedAttrTypes, &accessPolicyTestExpectedModel{
			Role:       optionalString(test.GetExpected().GetRole()),
			Kubernetes: kubernetesToObject(ctx, groups, diags),
		}, diags),
	}, diags)
}

// kubernetesToObject encodes impersonation; a nil groups pointer means it is not set. An empty
// groups slice stays a non-null empty list so `groups = []` round-trips.
func kubernetesToObject(ctx context.Context, groups *[]string, diags *diag.Diagnostics) types.Object {
	if groups == nil {
		return types.ObjectNull(accessPolicyKubernetesAttrTypes)
	}

	values := *groups
	if values == nil {
		values = []string{}
	}

	impersonate := objectFrom(ctx, accessPolicyImpersonateAttrTypes, &accessPolicyImpersonateModel{
		Groups: stringList(ctx, values, diags),
	}, diags)

	return objectFrom(ctx, accessPolicyKubernetesAttrTypes, &accessPolicyKubernetesModel{Impersonate: impersonate}, diags)
}

// stringList encodes a string slice as a non-null list.
func stringList(ctx context.Context, values []string, diags *diag.Diagnostics) types.List {
	if values == nil {
		values = []string{}
	}

	list, d := types.ListValueFrom(ctx, types.StringType, values)
	diags.Append(d...)

	return list
}

// listOf builds a list of objects of the given attribute types.
func listOf(attrTypes map[string]attr.Type, values []attr.Value, diags *diag.Diagnostics) types.List {
	list, d := types.ListValue(types.ObjectType{AttrTypes: attrTypes}, values)
	diags.Append(d...)

	return list
}

// validateAccessPolicyConfig checks what the schema validators cannot; values that are not known yet are skipped.
func validateAccessPolicyConfig(ctx context.Context, config accessPolicyModel, diags *diag.Diagnostics) {
	if !config.UserGroups.IsNull() && !config.UserGroups.IsUnknown() {
		for groupName, element := range config.UserGroups.Elements() {
			group := decodeObject[accessPolicyUserGroupModel](ctx, element, diags)
			if group == nil || group.Users.IsNull() || group.Users.IsUnknown() {
				continue
			}

			base := path.Root("user_groups").AtMapKey(groupName).AtName("users")

			for i, userElement := range group.Users.Elements() {
				if user := decodeObject[accessPolicyUserMatcherModel](ctx, userElement, diags); user != nil {
					validateUserMatcher(user, base.AtListIndex(i), diags)
				}
			}
		}
	}

	if !config.ClusterGroups.IsNull() && !config.ClusterGroups.IsUnknown() {
		for groupName, element := range config.ClusterGroups.Elements() {
			group := decodeObject[accessPolicyClusterGroupModel](ctx, element, diags)
			if group == nil || group.Clusters.IsNull() || group.Clusters.IsUnknown() {
				continue
			}

			base := path.Root("cluster_groups").AtMapKey(groupName).AtName("clusters")

			for i, clusterElement := range group.Clusters.Elements() {
				if cluster := decodeObject[accessPolicyClusterMatcherModel](ctx, clusterElement, diags); cluster != nil {
					validateGlob(cluster.Match, base.AtListIndex(i).AtName("match"), diags)
				}
			}
		}
	}

	validateAccessPolicyRules(ctx, config, diags)
}

func validateGlob(match types.String, at path.Path, diags *diag.Diagnostics) {
	if match.IsNull() || match.IsUnknown() {
		return
	}

	if _, err := filepath.Match(match.ValueString(), ""); err != nil {
		diags.AddAttributeError(at, "Invalid match pattern", err.Error())
	}
}

func validateUserMatcher(user *accessPolicyUserMatcherModel, at path.Path, diags *diag.Diagnostics) {
	validateGlob(user.Match, at.AtName("match"), diags)

	if user.LabelSelectors.IsNull() || user.LabelSelectors.IsUnknown() {
		return
	}

	selectors := make([]string, 0, len(user.LabelSelectors.Elements()))

	for _, element := range user.LabelSelectors.Elements() {
		value, ok := element.(types.String)
		if !ok || value.IsNull() || value.IsUnknown() {
			return
		}

		selectors = append(selectors, value.ValueString())
	}

	if _, err := labels.ParseSelectors([]string{strings.Join(selectors, ",")}); err != nil {
		diags.AddAttributeError(at.AtName("label_selectors"), "Invalid label selectors", err.Error())
	}
}

func validateAccessPolicyRules(ctx context.Context, config accessPolicyModel, diags *diag.Diagnostics) {
	if config.Rules.IsNull() || config.Rules.IsUnknown() {
		return
	}

	for i, element := range config.Rules.Elements() {
		rule := decodeObject[accessPolicyRuleModel](ctx, element, diags)
		if rule == nil {
			continue
		}

		base := path.Root("rules").AtListIndex(i)

		if !config.UserGroups.IsUnknown() {
			validateGroupRefs(rule.Users, config.UserGroups, "user", base.AtName("users"), diags)
		}

		if !config.ClusterGroups.IsUnknown() {
			validateGroupRefs(rule.Clusters, config.ClusterGroups, "cluster", base.AtName("clusters"), diags)
		}
	}
}

func validateGroupRefs(refs types.List, groups types.Map, kind string, at path.Path, diags *diag.Diagnostics) {
	if refs.IsNull() || refs.IsUnknown() {
		return
	}

	for j, element := range refs.Elements() {
		value, ok := element.(types.String)
		if !ok || value.IsNull() || value.IsUnknown() || !strings.HasPrefix(value.ValueString(), accessPolicyGroupPrefix) {
			continue
		}

		groupName := strings.TrimPrefix(value.ValueString(), accessPolicyGroupPrefix)

		if _, found := groups.Elements()[groupName]; !found {
			diags.AddAttributeError(
				at.AtListIndex(j),
				"Undefined "+kind+" group",
				"The "+kind+" group "+groupName+" referenced here is not defined in "+kind+"_groups.",
			)
		}
	}
}
