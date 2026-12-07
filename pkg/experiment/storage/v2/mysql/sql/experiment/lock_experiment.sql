SELECT
    id
FROM
    experiment
WHERE
    id = ? AND
    environment_id = ?
FOR UPDATE
