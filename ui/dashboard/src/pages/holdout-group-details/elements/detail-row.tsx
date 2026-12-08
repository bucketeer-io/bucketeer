import { ReactNode } from 'react';

// A label and its value in a card of the page.
const DetailRow = ({
  label,
  children
}: {
  label: string;
  children: ReactNode;
}) => (
  <div className="flex items-start gap-x-4">
    <p className="w-[200px] min-w-[200px] typo-para-small text-gray-600 pt-0.5">
      {label}
    </p>
    <div className="flex-1 typo-para-medium text-gray-700 break-words">
      {children}
    </div>
  </div>
);

export default DetailRow;
