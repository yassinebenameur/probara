import type { CertificateHistory, CertificateInventoryPage, DomainInventoryPage } from '../types';
import { apiRequest, withQuery } from './core';

// Certificate and domain inventory: read-only, built from what checks
// already record.

export interface CertificateInventoryParams {
  expiring_within_days?: number;
  changed_within_days?: number;
  q?: string;
  monitor_id?: string;
  page?: number;
  page_size?: number;
}

/** The certificates in use, soonest expiry first. */
export async function getCertificateInventory(params?: CertificateInventoryParams): Promise<CertificateInventoryPage> {
  return apiRequest<CertificateInventoryPage>(
    'GET',
    withQuery('/v1/inventory/certificates', {
      expiring_within_days: params?.expiring_within_days,
      changed_within_days: params?.changed_within_days,
      q: params?.q || undefined,
      monitor_id: params?.monitor_id,
      page: params?.page,
      page_size: params?.page_size,
    })
  );
}

/** Every certificate one monitor has seen, in use first. */
export async function getMonitorCertificateHistory(monitorId: string): Promise<CertificateHistory> {
  return apiRequest<CertificateHistory>('GET', `/v1/inventory/certificates/${monitorId}/history`);
}

/** The domain monitors' registrations, soonest expiry first. */
export async function getDomainInventory(params?: { page?: number; page_size?: number }): Promise<DomainInventoryPage> {
  return apiRequest<DomainInventoryPage>(
    'GET',
    withQuery('/v1/inventory/domains', { page: params?.page, page_size: params?.page_size })
  );
}
