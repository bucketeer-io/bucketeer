import { describe, expect, it } from 'vitest';
import { toSegmentPickerParams } from './segment-picker';

describe('toSegmentPickerParams', () => {
  it('asks for the first segments of the environment without a search', () => {
    expect(toSegmentPickerParams('env-1')).toEqual({
      environmentId: 'env-1',
      pageSize: 50
    });
    expect(toSegmentPickerParams('env-1', '   ')).toEqual({
      environmentId: 'env-1',
      pageSize: 50
    });
  });

  it('sends the search, so that it is not limited to the pages loaded so far', () => {
    expect(toSegmentPickerParams('env-1', ' internal ')).toEqual({
      environmentId: 'env-1',
      pageSize: 50,
      searchKeyword: 'internal'
    });
  });

  it('takes the page size', () => {
    expect(toSegmentPickerParams('env-1', 'beta', 20)).toMatchObject({
      pageSize: 20,
      searchKeyword: 'beta'
    });
  });
});
