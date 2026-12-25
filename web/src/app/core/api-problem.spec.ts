import { HttpErrorResponse } from '@angular/common/http';
import { TimeoutError } from 'rxjs';
import { toApiProblem } from './api-problem';

const http = (status: number, error?: unknown) => new HttpErrorResponse({ status, error });

describe('toApiProblem', () => {
  it('phân loại lỗi phía client', () => {
    expect(toApiProblem(new TimeoutError()).code).toBe('TIMEOUT');
    expect(toApiProblem(new Error('x')).code).toBe('UNKNOWN');
    expect(toApiProblem(http(0)).code).toBe('NETWORK');
    expect(toApiProblem(http(413)).code).toBe('PAYLOAD_TOO_LARGE');
  });

  it('đọc code và details từ body server, chỉ giữ giá trị string', () => {
    const p = toApiProblem(
      http(422, {
        error: { code: 'VALIDATION_ERROR', details: { currency: 'bad', amountCents: 5 } },
      }),
    );
    expect(p.code).toBe('VALIDATION_ERROR');
    expect(p.fieldErrors).toEqual({ currency: 'bad' });
    expect(p.message).toBe('Please fix the highlighted fields.');
  });

  it('không phản chiếu message server vào thông báo người dùng', () => {
    const p = toApiProblem(
      http(500, { error: { code: 'INTERNAL', message: '<script>x</script>' } }),
    );
    expect(p.code).toBe('INTERNAL');
    expect(p.message).not.toContain('script');
  });

  it('suy theo status khi body không hợp lệ', () => {
    expect(toApiProblem(http(404, 'not json')).code).toBe('NOT_FOUND');
    expect(toApiProblem(http(503)).code).toBe('INTERNAL');
    expect(toApiProblem(http(400)).code).toBe('UNKNOWN');
  });

  it('bỏ qua code lạ từ server', () => {
    expect(toApiProblem(http(400, { error: { code: 'WEIRD' } })).code).toBe('UNKNOWN');
  });
});
