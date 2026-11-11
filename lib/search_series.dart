import 'catalog_sort.dart';
import 'hongguo_series.dart';
import 'models.dart';

List<Drama> groupSearchSeries(List<Drama> items) {
  final groups = <String, List<({Drama drama, int season, int index})>>{};
  final order = <String>[];
  for (var index = 0; index < items.length; index++) {
    final drama = items[index];
    final split = splitSeasonTitle(drama.title);
    final key = normalizedSearchText(split?.base ?? drama.title);
    final group = groups.putIfAbsent(key.isEmpty ? '#$index' : key, () {
      order.add(key.isEmpty ? '#$index' : key);
      return [];
    });
    group.add((drama: drama, season: split?.season ?? 1, index: index));
  }
  return [
    for (final key in order)
      for (final entry in groups[key]!..sort(_bySeason)) entry.drama,
  ];
}

int _bySeason(
  ({Drama drama, int season, int index}) a,
  ({Drama drama, int season, int index}) b,
) {
  final season = a.season.compareTo(b.season);
  return season != 0 ? season : a.index.compareTo(b.index);
}
