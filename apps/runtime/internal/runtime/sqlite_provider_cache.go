package runtime

import c "github.com/JonZhang3/hearth/internal/contracts"

func (s *SQLiteStorage) GetProviderSnapshotCache(id string) (*c.ProviderSnapshotCache, error) {
	return s.providerCache.Get(id)
}

func (s *SQLiteStorage) SaveProviderSnapshotCache(cache c.ProviderSnapshotCache) (*c.ProviderSnapshotCache, error) {
	return s.providerCache.Save(cache)
}
