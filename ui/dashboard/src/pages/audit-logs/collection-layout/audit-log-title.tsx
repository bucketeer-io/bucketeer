import { Trans } from 'react-i18next';
import { Link, useNavigate } from 'react-router';
import { useTranslation } from 'i18n';
import { DomainEventEntityType, DomainEventType } from '@types';
import { getAuditLogTitleKey, getPathName } from '../utils';
import useEntityLocalized from './use-entity-localized';

interface Props {
  isHaveEntityData: boolean;
  entityId?: string;
  username: string;
  action: string;
  type: DomainEventType;
  entityType: DomainEventEntityType;
  entityName: string;
  urlCode: string;
  additionalText?: string;
}

const AuditLogTitle = ({
  isHaveEntityData,
  entityId,
  username,
  action,
  type,
  entityType,
  entityName,
  urlCode,
  additionalText
}: Props) => {
  useTranslation('table');
  const { getEntityLocalized } = useEntityLocalized();
  const navigate = useNavigate();

  return (
    <Trans
      i18nKey={getAuditLogTitleKey(type, entityType, isHaveEntityData)}
      values={{
        username,
        action,
        entityType: getEntityLocalized(entityType),
        entityName,
        additionalText
      }}
      components={{
        b: <span className="font-bold text-gray-700" />,
        highlight: (
          <Link
            to={getPathName(entityId, entityType, type) as string}
            onClick={e => {
              e.preventDefault();
              e.stopPropagation();
              const pathName = getPathName(entityId, entityType, type);
              if (pathName) navigate(`/${urlCode}${pathName}`);
            }}
            className="text-primary-500 underline truncate"
          />
        )
      }}
    />
  );
};

export default AuditLogTitle;
