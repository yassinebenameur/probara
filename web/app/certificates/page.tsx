'use client';

import { useEffect, useState } from 'react';
import Page from '@/components/ui/Page';
import PageHeader from '@/components/ui/PageHeader';
import TableSkeleton from '@/components/ui/TableSkeleton';
import Tabs, { TabPanel, useUrlTab } from '@/components/ui/Tabs';
import CertificateInventory from '@/components/certificates/CertificateInventory';
import DomainInventory from '@/components/certificates/DomainInventory';
import { parseCertificateFilter, type CertificateFilterState } from '@/lib/certificate-inventory';

type InventoryTab = 'certificates' | 'domains';

// The certificate and domain inventory: what the workspace's monitors
// already observe (no probing of its own). The ingest records it as checks
// run; this page only reads it (lib/api/inventory.ts).
export default function CertificatesPage() {
  const [tab, setTab] = useUrlTab<InventoryTab>(['certificates', 'domains']);
  // The filter deep link (?q=, ?expiring=1, ?changed=1) is read after mount,
  // as useUrlTab reads ?tab=, so the server render and the first client
  // render agree. The tab keeps it in the URL, so it is read again when the
  // tab mounts anew (after a visit to Domains).
  const [mounted, setMounted] = useState(false);
  useEffect(() => setMounted(true), []);
  const initialFilter: CertificateFilterState | null =
    mounted && tab === 'certificates' ? parseCertificateFilter(new URLSearchParams(window.location.search)) : null;

  return (
    <Page width="data">
      <PageHeader
        title="Certificates"
        subtitle="The TLS certificates and domain registrations your monitors see, soonest expiry first, with every certificate change."
      />
      <Tabs
        tabs={[
          { id: 'certificates', label: 'Certificates' },
          { id: 'domains', label: 'Domains' },
        ]}
        active={tab}
        onChange={setTab}
        label="Inventory"
        idBase="inventory"
      />
      <TabPanel idBase="inventory" id={tab}>
        {tab === 'certificates' &&
          (initialFilter ? (
            <CertificateInventory initialFilter={initialFilter} />
          ) : (
            <TableSkeleton rows={5} columns={4} label="Loading certificates" />
          ))}
        {tab === 'domains' && <DomainInventory />}
      </TabPanel>
    </Page>
  );
}
