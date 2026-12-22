SELECT
    organization.id,
    organization.name,
    organization.owner_email,
    organization.url_code,
    organization.description,
    organization.disabled,
    organization.archived,
    organization.trial,
    organization.system_admin,
    organization.created_at,
    organization.updated_at,
    (SELECT COUNT(1) FROM project WHERE project.organization_id = organization.id) AS projects,
    (SELECT COUNT(1) FROM environment_v2 WHERE environment_v2.organization_id = organization.id) AS environments,
    (SELECT COUNT(1) FROM account_v2 WHERE account_v2.organization_id = organization.id) AS users
FROM
    organization
%s
%s
%s
