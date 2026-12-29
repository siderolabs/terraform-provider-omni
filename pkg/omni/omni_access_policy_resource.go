// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package omni

import (
	"context"

	"github.com/cosi-project/runtime/pkg/safe"
	cosistate "github.com/cosi-project/runtime/pkg/state"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/siderolabs/omni/client/pkg/omni/resources/auth"
)

// Ensure the resource satisfies the framework interfaces.
var (
	_ resource.Resource                   = (*accessPolicyResource)(nil)
	_ resource.ResourceWithConfigure      = (*accessPolicyResource)(nil)
	_ resource.ResourceWithImportState    = (*accessPolicyResource)(nil)
	_ resource.ResourceWithValidateConfig = (*accessPolicyResource)(nil)
)

// accessPolicyResource implements the omni_access_policy resource.
type accessPolicyResource struct {
	data *providerData
}

// NewAccessPolicyResource returns a new omni_access_policy resource.
func NewAccessPolicyResource() resource.Resource {
	return &accessPolicyResource{}
}

// Metadata implements resource.Resource.
func (r *accessPolicyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_access_policy"
}

func nonEmptyStrings() validator.List {
	return listvalidator.ValueStringsAre(stringvalidator.LengthAtLeast(1))
}

func impersonateAttribute(description string) schema.Attribute {
	return schema.SingleNestedAttribute{
		Optional:    true,
		Description: description,
		Attributes: map[string]schema.Attribute{
			"impersonate": schema.SingleNestedAttribute{
				Required:    true,
				Description: "Kubernetes impersonation settings.",
				Attributes: map[string]schema.Attribute{
					"groups": schema.ListAttribute{
						Required:    true,
						ElementType: types.StringType,
						Description: "Kubernetes groups to impersonate. May be empty.",
						Validators:  []validator.List{nonEmptyStrings()},
					},
				},
			},
		},
	}
}

// Schema implements resource.Resource.
func (r *accessPolicyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the Omni access policy (ACLs). This is an instance-wide singleton (`" + auth.AccessPolicyID + "`): " +
			"applying this resource replaces the entire access policy. ACLs grant access without revoking the Omni role " +
			"of an account. Only `Admin` identities can view or modify ACLs.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The resource ID. Always `" + auth.AccessPolicyID + "`, as the access policy is a singleton.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"user_groups": schema.MapNestedAttribute{
				Optional:    true,
				Description: "Named groups of users, referenced from rules as `group/<name>`.",
				Validators:  []validator.Map{mapvalidator.SizeAtLeast(1)},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"users": schema.ListNestedAttribute{
							Required:    true,
							Description: "The users matched by the group. Each entry sets exactly one of `name`, `match` or `label_selectors`.",
							Validators:  []validator.List{listvalidator.SizeAtLeast(1)},
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"name": schema.StringAttribute{
										Optional:    true,
										Description: "The exact user identity (email or service account full ID).",
										Validators: []validator.String{
											stringvalidator.LengthAtLeast(1),
											stringvalidator.ExactlyOneOf(
												path.MatchRelative().AtParent().AtName("match"),
												path.MatchRelative().AtParent().AtName("label_selectors"),
											),
										},
									},
									"match": schema.StringAttribute{
										Optional:    true,
										Description: "A glob pattern matched against the user name.",
										Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
									},
									"label_selectors": schema.ListAttribute{
										Optional:    true,
										ElementType: types.StringType,
										Description: "Label selectors matched against the user labels; the entries are combined with a comma.",
										Validators: []validator.List{
											listvalidator.SizeAtLeast(1),
											nonEmptyStrings(),
										},
									},
								},
							},
						},
					},
				},
			},
			"cluster_groups": schema.MapNestedAttribute{
				Optional:    true,
				Description: "Named groups of clusters, referenced from rules as `group/<name>`.",
				Validators:  []validator.Map{mapvalidator.SizeAtLeast(1)},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"clusters": schema.ListNestedAttribute{
							Required:    true,
							Description: "The clusters matched by the group. Each entry sets exactly one of `name` or `match`.",
							Validators:  []validator.List{listvalidator.SizeAtLeast(1)},
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"name": schema.StringAttribute{
										Optional:    true,
										Description: "The exact cluster name.",
										Validators: []validator.String{
											stringvalidator.LengthAtLeast(1),
											stringvalidator.ExactlyOneOf(path.MatchRelative().AtParent().AtName("match")),
										},
									},
									"match": schema.StringAttribute{
										Optional: true,
										Description: "A glob pattern matched against the cluster name. `*` matches all clusters and also applies the rule's role " +
											"to lists of resources across all clusters.",
										Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
									},
								},
							},
						},
					},
				},
			},
			"rules": schema.ListNestedAttribute{
				Optional: true,
				Description: "Access rules granting roles and Kubernetes impersonation groups on matching users and clusters. " +
					"All matching rules are combined: the highest role and the union of impersonated groups apply.",
				Validators: []validator.List{listvalidator.SizeAtLeast(1)},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"users": schema.ListAttribute{
							Required:    true,
							ElementType: types.StringType,
							Description: "User names, or `group/<name>` references to `user_groups`.",
							Validators:  []validator.List{listvalidator.SizeAtLeast(1), nonEmptyStrings()},
						},
						"clusters": schema.ListAttribute{
							Required:    true,
							ElementType: types.StringType,
							Description: "Cluster names, or `group/<name>` references to `cluster_groups`.",
							Validators:  []validator.List{listvalidator.SizeAtLeast(1), nonEmptyStrings()},
						},
						"role": schema.StringAttribute{
							Optional:    true,
							Description: "The role granted on the matched clusters. " + describeOneOf(accessPolicyRoleNames),
							Validators:  []validator.String{stringvalidator.OneOf(accessPolicyRoleNames...)},
						},
						"kubernetes": impersonateAttribute("Kubernetes access granted by the rule."),
					},
				},
			},
			"tests": schema.ListNestedAttribute{
				Optional:    true,
				Description: "Tests Omni evaluates against the policy; a policy with failing tests is rejected.",
				Validators:  []validator.List{listvalidator.SizeAtLeast(1)},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							Required:    true,
							Description: "The test name.",
							Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
						},
						"user": schema.SingleNestedAttribute{
							Required:    true,
							Description: "The user the test evaluates.",
							Attributes: map[string]schema.Attribute{
								"name": schema.StringAttribute{
									Required:    true,
									Description: "The user name.",
									Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
								},
								"labels": schema.MapAttribute{
									Optional:    true,
									ElementType: types.StringType,
									Description: "The user labels.",
									Validators:  []validator.Map{mapvalidator.SizeAtLeast(1)},
								},
							},
						},
						"cluster": schema.SingleNestedAttribute{
							Required:    true,
							Description: "The cluster the test evaluates.",
							Attributes: map[string]schema.Attribute{
								"name": schema.StringAttribute{
									Required:    true,
									Description: "The cluster name.",
									Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
								},
							},
						},
						"expected": schema.SingleNestedAttribute{
							Required:    true,
							Description: "The expected access.",
							Attributes: map[string]schema.Attribute{
								"role": schema.StringAttribute{
									Optional:    true,
									Description: "The expected role. " + describeOneOf(accessPolicyRoleNames),
									Validators:  []validator.String{stringvalidator.OneOf(accessPolicyRoleNames...)},
								},
								"kubernetes": impersonateAttribute("The expected Kubernetes access."),
							},
						},
					},
				},
			},
		},
	}
}

// Configure implements resource.ResourceWithConfigure.
func (r *accessPolicyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = providerDataFromResource(req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig implements resource.ResourceWithValidateConfig.
func (r *accessPolicyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config accessPolicyModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)

	if resp.Diagnostics.HasError() {
		return
	}

	validateAccessPolicyConfig(ctx, config, &resp.Diagnostics)
}

// Create implements resource.Resource.
func (r *accessPolicyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan accessPolicyModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	if resp.Diagnostics.HasError() {
		return
	}

	policy := auth.NewAccessPolicy()

	applyAccessPolicyModel(ctx, plan, policy, &resp.Diagnostics)

	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.data.state.Create(ctx, policy); err != nil {
		if cosistate.IsConflictError(err) {
			resp.Diagnostics.AddError(
				"Omni access policy already exists",
				"The access policy is an Omni-wide singleton and is already configured. "+
					"Import it instead: terraform import <address> "+auth.AccessPolicyID+"\n\n"+err.Error(),
			)

			return
		}

		errToDiag(&resp.Diagnostics, "Failed to create Omni access policy", err)

		return
	}

	plan.ID = types.StringValue(auth.AccessPolicyID)

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read implements resource.Resource.
func (r *accessPolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state accessPolicyModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	if resp.Diagnostics.HasError() {
		return
	}

	policy, err := safe.ReaderGetByID[*auth.AccessPolicy](ctx, r.data.state, auth.AccessPolicyID)
	if err != nil {
		if cosistate.IsNotFoundError(err) {
			resp.State.RemoveResource(ctx)

			return
		}

		errToDiag(&resp.Diagnostics, "Failed to read Omni access policy", err)

		return
	}

	accessPolicyToModel(ctx, policy, &state, &resp.Diagnostics)

	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update implements resource.Resource.
func (r *accessPolicyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan accessPolicyModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	if resp.Diagnostics.HasError() {
		return
	}

	updateWithDiags(ctx, r.data.state, auth.NewAccessPolicy().Metadata(), &resp.Diagnostics, "Failed to update Omni access policy",
		func(policy *auth.AccessPolicy) {
			applyAccessPolicyModel(ctx, plan, policy, &resp.Diagnostics)
		})

	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = types.StringValue(auth.AccessPolicyID)

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete implements resource.Resource.
func (r *accessPolicyResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.data.state.TeardownAndDestroy(ctx, auth.NewAccessPolicy().Metadata()); err != nil {
		if cosistate.IsNotFoundError(err) {
			return
		}

		errToDiag(&resp.Diagnostics, "Failed to destroy Omni access policy", err)
	}
}

// ImportState implements resource.ResourceWithImportState. The access policy is a singleton, so the
// import ID is ignored and the well-known resource ID is always used.
func (r *accessPolicyResource) ImportState(ctx context.Context, _ resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), auth.AccessPolicyID)...)
}
