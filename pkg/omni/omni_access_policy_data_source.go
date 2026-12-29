// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package omni

import (
	"context"

	"github.com/cosi-project/runtime/pkg/safe"
	cosistate "github.com/cosi-project/runtime/pkg/state"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/siderolabs/omni/client/pkg/omni/resources/auth"
)

// Ensure the data source satisfies the framework interfaces.
var (
	_ datasource.DataSource              = (*accessPolicyDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*accessPolicyDataSource)(nil)
)

// accessPolicyDataSource implements the omni_access_policy data source.
type accessPolicyDataSource struct {
	data *providerData
}

// NewAccessPolicyDataSource returns a new omni_access_policy data source.
func NewAccessPolicyDataSource() datasource.DataSource {
	return &accessPolicyDataSource{}
}

// Metadata implements datasource.DataSource.
func (d *accessPolicyDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_access_policy"
}

func computedImpersonateAttribute(description string) schema.Attribute {
	return schema.SingleNestedAttribute{
		Computed:    true,
		Description: description,
		Attributes: map[string]schema.Attribute{
			"impersonate": schema.SingleNestedAttribute{
				Computed:    true,
				Description: "Kubernetes impersonation settings.",
				Attributes: map[string]schema.Attribute{
					"groups": schema.ListAttribute{
						Computed:    true,
						ElementType: types.StringType,
						Description: "Kubernetes groups to impersonate.",
					},
				},
			},
		},
	}
}

// Schema implements datasource.DataSource.
func (d *accessPolicyDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads the Omni access policy (ACLs). Only `Admin` identities can read the access policy.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The resource ID. Always `" + auth.AccessPolicyID + "`.",
			},
			"user_groups": schema.MapNestedAttribute{
				Computed:    true,
				Description: "Named groups of users.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"users": schema.ListNestedAttribute{
							Computed:    true,
							Description: "The users matched by the group.",
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"name":  schema.StringAttribute{Computed: true, Description: "The exact user name."},
									"match": schema.StringAttribute{Computed: true, Description: "A glob pattern matched against the user name."},
									"label_selectors": schema.ListAttribute{
										Computed:    true,
										ElementType: types.StringType,
										Description: "Label selectors matched against the user labels.",
									},
								},
							},
						},
					},
				},
			},
			"cluster_groups": schema.MapNestedAttribute{
				Computed:    true,
				Description: "Named groups of clusters.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"clusters": schema.ListNestedAttribute{
							Computed:    true,
							Description: "The clusters matched by the group.",
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"name":  schema.StringAttribute{Computed: true, Description: "The exact cluster name."},
									"match": schema.StringAttribute{Computed: true, Description: "A glob pattern matched against the cluster name."},
								},
							},
						},
					},
				},
			},
			"rules": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The access rules.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"users":      schema.ListAttribute{Computed: true, ElementType: types.StringType, Description: "User names or `group/<name>` references."},
						"clusters":   schema.ListAttribute{Computed: true, ElementType: types.StringType, Description: "Cluster names or `group/<name>` references."},
						"role":       schema.StringAttribute{Computed: true, Description: "The role granted on the matched clusters."},
						"kubernetes": computedImpersonateAttribute("Kubernetes access granted by the rule."),
					},
				},
			},
			"tests": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The tests evaluated against the policy.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{Computed: true, Description: "The test name."},
						"user": schema.SingleNestedAttribute{
							Computed:    true,
							Description: "The user the test evaluates.",
							Attributes: map[string]schema.Attribute{
								"name":   schema.StringAttribute{Computed: true, Description: "The user name."},
								"labels": schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: "The user labels."},
							},
						},
						"cluster": schema.SingleNestedAttribute{
							Computed:    true,
							Description: "The cluster the test evaluates.",
							Attributes: map[string]schema.Attribute{
								"name": schema.StringAttribute{Computed: true, Description: "The cluster name."},
							},
						},
						"expected": schema.SingleNestedAttribute{
							Computed:    true,
							Description: "The expected access.",
							Attributes: map[string]schema.Attribute{
								"role":       schema.StringAttribute{Computed: true, Description: "The expected role."},
								"kubernetes": computedImpersonateAttribute("The expected Kubernetes access."),
							},
						},
					},
				},
			},
		},
	}
}

// Configure implements datasource.DataSourceWithConfigure.
func (d *accessPolicyDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.data = providerDataFromResource(req.ProviderData, &resp.Diagnostics)
}

// Read implements datasource.DataSource.
func (d *accessPolicyDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	policy, err := safe.ReaderGetByID[*auth.AccessPolicy](ctx, d.data.state, auth.AccessPolicyID)
	if err != nil {
		if cosistate.IsNotFoundError(err) {
			resp.Diagnostics.AddError("Omni access policy not found", "No access policy is configured on this Omni instance.")

			return
		}

		errToDiag(&resp.Diagnostics, "Failed to read Omni access policy", err)

		return
	}

	var state accessPolicyModel

	accessPolicyToModel(ctx, policy, &state, &resp.Diagnostics)

	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
