import PageLayout from 'elements/page-layout';
import ExperimentForm from './experiment-form';

const PageContent = () => {
  return (
    <PageLayout.Content className="min-w-[900px] p-6">
      <ExperimentForm />
    </PageLayout.Content>
  );
};

export default PageContent;
