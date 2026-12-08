// Synthetic example; not actual DayZ vanilla source.
class DemoBase
{
    void Init() {}
};
class DemoItem: DemoBase
{
    override void Init() { super.Init(); }
    int GetQuantity() { return 5; }
};
